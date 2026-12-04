// Package stored implements stored-value products: gift cards, meal subscriptions and
// platform-wide rewards. Each holds a customer liability, so every balance change is an
// append-only ledger row, redemptions are unique per payment, and refunds restore value.
package stored

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/rate"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB       *db.DB
	Orders   *order.Service
	Payments *payment.Service
	Key      []byte // 32-byte key for gift-card code encryption
	redeem   *rate.Limiter
}

func New(d *db.DB, o *order.Service, p *payment.Service, secret string) *Module {
	k := sha256.Sum256([]byte("giftcard:" + secret))
	return &Module{DB: d, Orders: o, Payments: p, Key: k[:], redeem: rate.New(10, 10*time.Minute)}
}

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	gift := rt.With("giftcards")
	gift.Tenant("GET", "/gift-cards", auth.PermGiftManage, 200, m.listCards)
	gift.Tenant("POST", "/gift-cards/{id}/void", auth.PermGiftManage, 200, m.voidCard)
	gift.Tenant("POST", "/orders/{id}/redeem-gift-card", auth.PermGiftRedeem, 200, m.redeemStaff)
	rt.Public("POST", "/public/restaurants/{id}/gift-cards", 201, m.purchase) // customer or guest purchaser
	rt.Customer("GET", "/customer/gift-cards", 200, m.myCards)
	rt.Public("POST", "/public/gift-cards/balance", 200, m.balance)
}

// ---- code handling ----

func (m *Module) hashCode(code string) string {
	h := sha256.Sum256([]byte("gc:" + normalise(code)))
	return hex.EncodeToString(h[:])
}

func normalise(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
}

// newCode returns a 16-char code from an unambiguous alphabet (~80 bits), formatted XXXX-XXXX-XXXX-XXXX.
func newCode() (string, error) {
	const alpha = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, x := range b {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(alpha[int(x)%len(alpha)])
	}
	return sb.String(), nil
}

func (m *Module) encrypt(plain string) ([]byte, error) {
	blk, err := aes.NewCipher(m.Key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.Seal(nonce, nonce, []byte(plain), nil), nil
}

func (m *Module) decrypt(b []byte) (string, error) {
	blk, err := aes.NewCipher(m.Key)
	if err != nil {
		return "", err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return "", err
	}
	if len(b) < g.NonceSize() {
		return "", errors.New("bad ciphertext")
	}
	out, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], nil)
	return string(out), err
}

// ---- purchase (online, gateway-paid) ----

type PurchaseIn struct {
	ID            uuid.UUID `json:"id"` // client-generated idempotency id
	AmountCents   int64     `json:"amount_cents"`
	Method        string    `json:"method"`
	Reference     string    `json:"reference"`
	RecipientName string    `json:"recipient_name"`
	Message       string    `json:"message"`
}

const minGift, maxGift = 1000, 200000

func (m *Module) purchase(r *http.Request, ptx pgx.Tx) (any, error) {
	branch, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in PurchaseIn
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.ID == uuid.Nil {
		return nil, httpx.BadRequest("purchase id (client generated uuid) is required")
	}
	if in.AmountCents < minGift || in.AmountCents > maxGift {
		return nil, httpx.BadRequest("gift card value must be between RM10 and RM2,000")
	}
	if len(in.Message) > 300 || len(in.RecipientName) > 100 {
		return nil, httpx.BadRequest("message too long")
	}
	if !m.redeem.Allow("buy:" + rate.IP(r)) {
		return nil, httpx.Err(429, "rate_limited", "too many attempts, slow down")
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT b.merchant_id FROM branches b JOIN merchants mc ON mc.id=b.merchant_id JOIN merchant_profiles p ON p.merchant_id=mc.id
		WHERE b.id=$1 AND b.active AND mc.status='active' AND p.listed AND merchant_has_module(mc.id,'giftcards')`, branch).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("restaurant")
	}
	var buyer *uuid.UUID
	if cid := httpx.IdentityFrom(r.Context()); cid != nil && cid.CustomerID != uuid.Nil {
		c := cid.CustomerID
		buyer = &c
	}
	var out map[string]any
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		// Idempotent replay: the same purchase id returns the same card, never a second charge.
		var enc []byte
		var bal int64
		err := tx.QueryRow(r.Context(), `SELECT code_enc,initial_cents FROM gift_cards WHERE id=$1`, in.ID).Scan(&enc, &bal)
		if err == nil {
			code, derr := m.decrypt(enc)
			if derr != nil {
				return derr
			}
			out = map[string]any{"id": in.ID, "code": code, "amount_cents": bal, "replayed": true}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		ref, err := m.Payments.Providers.ChargeOnline(r.Context(), in.Method, in.AmountCents, in.ID.String(), in.Reference)
		if err != nil {
			return err
		}
		code, err := newCode()
		if err != nil {
			return err
		}
		enc, err = m.encrypt(code)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO gift_cards(id,merchant_id,code_hash,code_enc,code_last4,initial_cents,balance_cents,purchaser_customer_id,recipient_name,message,expires_at)
			VALUES($1,$2,$3,$4,$5,$6,$6,$7,$8,$9,now()+interval '2 years')`, in.ID, merchant, m.hashCode(code), enc, code[len(code)-4:], in.AmountCents, buyer, in.RecipientName, in.Message); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO gift_card_ledger(merchant_id,card_id,kind,amount_cents,memo) VALUES($1,$2,'issue',$3,$4)`, merchant, in.ID, in.AmountCents, "purchase "+ref); err != nil {
			return err
		}
		// Gift card sales are a liability, not revenue: booked as their own ledger type.
		if err := payment.BookLedger(r.Context(), tx, merchant, "gift_card_sale", in.Method, in.AmountCents, "gift card "+in.ID.String()); err != nil {
			return err
		}
		out = map[string]any{"id": in.ID, "code": code, "amount_cents": in.AmountCents}
		return nil
	})
	return out, err
}

func (m *Module) myCards(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT g.id,g.merchant_id,mc.name,g.code_last4,g.initial_cents,g.balance_cents,g.status,g.expires_at FROM gift_cards g JOIN merchants mc ON mc.id=g.merchant_id WHERE g.purchaser_customer_id=$1 ORDER BY g.created_at DESC`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID         uuid.UUID  `json:"id"`
		MerchantID uuid.UUID  `json:"merchant_id"`
		Restaurant string     `json:"restaurant"`
		Last4      string     `json:"code_last4"`
		Initial    int64      `json:"initial_cents"`
		Balance    int64      `json:"balance_cents"`
		Status     string     `json:"status"`
		Expires    *time.Time `json:"expires_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.MerchantID, &x.Restaurant, &x.Last4, &x.Initial, &x.Balance, &x.Status, &x.Expires)
		return x, err
	})
}

// balance lets a holder check a code. Rate-limited per IP so codes cannot be enumerated.
func (m *Module) balance(r *http.Request, tx pgx.Tx) (any, error) {
	var in struct {
		Code string `json:"code"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	key := "bal:" + rate.IP(r)
	if m.redeem.Locked(key) {
		return nil, httpx.Err(429, "rate_limited", "too many attempts, try again later")
	}
	var bal int64
	var status string
	var exp *time.Time
	var merchant string
	err := tx.QueryRow(r.Context(), `SELECT g.balance_cents,g.status,g.expires_at,mc.name FROM gift_cards g JOIN merchants mc ON mc.id=g.merchant_id WHERE g.code_hash=$1`, m.hashCode(in.Code)).Scan(&bal, &status, &exp, &merchant)
	if err != nil {
		m.redeem.Fail(key)
		return nil, httpx.NotFound("gift card") // identical response for wrong code / unknown card
	}
	return map[string]any{"restaurant": merchant, "balance_cents": bal, "status": status, "expires_at": exp}, nil
}

func (m *Module) listCards(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	// Merchants see last 4 digits only; the full code is never retrievable by staff.
	rows, err := tx.Query(r.Context(), `SELECT id,code_last4,initial_cents,balance_cents,status,expires_at,created_at FROM gift_cards ORDER BY created_at DESC LIMIT 300`)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID      uuid.UUID  `json:"id"`
		Last4   string     `json:"code_last4"`
		Initial int64      `json:"initial_cents"`
		Balance int64      `json:"balance_cents"`
		Status  string     `json:"status"`
		Expires *time.Time `json:"expires_at"`
		At      time.Time  `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Last4, &x.Initial, &x.Balance, &x.Status, &x.Expires, &x.At)
		return x, err
	})
}

func (m *Module) voidCard(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Reason) == "" {
		return nil, httpx.BadRequest("a reason is required")
	}
	var bal int64
	var status string
	if err := tx.QueryRow(r.Context(), `SELECT balance_cents,status FROM gift_cards WHERE id=$1 FOR UPDATE`, cid).Scan(&bal, &status); err != nil {
		return nil, httpx.NotFound("gift card")
	}
	if status == "void" {
		return map[string]any{"ok": true}, nil
	}
	if _, err := tx.Exec(r.Context(), `UPDATE gift_cards SET status='void',balance_cents=0 WHERE id=$1`, cid); err != nil {
		return nil, err
	}
	if bal > 0 {
		if _, err := tx.Exec(r.Context(), `INSERT INTO gift_card_ledger(merchant_id,card_id,kind,amount_cents,memo) VALUES($1,$2,'void',$3,$4)`, id.MerchantID, cid, -bal, in.Reason); err != nil {
			return nil, err
		}
	}
	return map[string]any{"ok": true, "voided_cents": bal}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "giftcard.void", EntityType: "gift_card", EntityID: cid.String(), Meta: map[string]any{"reason": in.Reason, "balance_cents": bal}})
}

// ---- redemption ----

// redeem applies up to `amount` of a card to an order as a tender. Idempotent per paymentID.
func (m *Module) redeem1(ctx context.Context, tx pgx.Tx, id *httpx.Identity, ord *order.Order, code string, paymentID uuid.UUID) (int64, error) {
	var cardID uuid.UUID
	var bal int64
	var status string
	var exp *time.Time
	err := tx.QueryRow(ctx, `SELECT id,balance_cents,status,expires_at FROM gift_cards WHERE code_hash=$1 FOR UPDATE`, m.hashCode(code)).Scan(&cardID, &bal, &status, &exp)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, httpx.NotFound("gift card")
	}
	if err != nil {
		return 0, err
	}
	// Replay of the same redemption returns the same result.
	var prev int64
	if err := tx.QueryRow(ctx, `SELECT -amount_cents FROM gift_card_ledger WHERE payment_id=$1 AND kind='redeem'`, paymentID).Scan(&prev); err == nil {
		return prev, nil
	}
	if status != "active" {
		return 0, httpx.Conflict("card_void", "this gift card is no longer valid")
	}
	if exp != nil && time.Now().After(*exp) {
		return 0, httpx.Conflict("card_expired", "this gift card has expired")
	}
	due := ord.TotalCents - (ord.PaidCents - ord.RefundedCents)
	amt := bal
	if due < amt {
		amt = due
	}
	if amt <= 0 {
		return 0, httpx.Conflict("nothing_to_redeem", "this card has no balance or the order is already paid")
	}
	if _, err := tx.Exec(ctx, `UPDATE gift_cards SET balance_cents=balance_cents-$2 WHERE id=$1`, cardID, amt); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO gift_card_ledger(merchant_id,card_id,kind,amount_cents,order_id,payment_id) VALUES($1,$2,'redeem',$3,$4,$5)`, id.MerchantID, cardID, -amt, ord.ID, paymentID); err != nil {
		return 0, err
	}
	if _, _, err := m.Payments.TakeInternal(ctx, tx, id, ord.ID, payment.TakeInput{ID: paymentID, Method: "gift_card", AmountCents: amt, Reference: "GC-" + cardID.String()[:8]}); err != nil {
		return 0, err
	}
	return amt, nil
}

func (m *Module) redeemStaff(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	oid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		ID   uuid.UUID `json:"id"`
		Code string    `json:"code"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.ID == uuid.Nil {
		return nil, httpx.BadRequest("redemption id (client generated uuid) is required")
	}
	// Brute-force protection: failed lookups count against the cashier's account.
	key := "red:" + id.UserID.String()
	if m.redeem.Locked(key) {
		return nil, httpx.Err(429, "rate_limited", "too many failed attempts, try again later")
	}
	o, err := m.Orders.Get(r.Context(), tx, oid, true)
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(o.BranchID) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	amt, err := m.redeem1(r.Context(), tx, id, o, in.Code, in.ID)
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) && he.Status == 404 {
			m.redeem.Fail(key)
		}
		return nil, err
	}
	return map[string]any{"redeemed_cents": amt}, nil
}

// RestoreCard returns refunded value to a gift card (called when a gift-card tender is refunded).
func RestoreCard(ctx context.Context, tx pgx.Tx, merchant, paymentID uuid.UUID, amount int64) error {
	var cardID uuid.UUID
	var status string
	err := tx.QueryRow(ctx, `SELECT l.card_id,c.status FROM gift_card_ledger l JOIN gift_cards c ON c.id=l.card_id WHERE l.payment_id=$1 AND l.kind='redeem'`, paymentID).Scan(&cardID, &status)
	if err != nil {
		return err
	}
	if status == "void" {
		return nil // voided cards stay at zero; the refund is a goodwill matter for the merchant
	}
	if _, err := tx.Exec(ctx, `UPDATE gift_cards SET balance_cents=LEAST(initial_cents,balance_cents+$2) WHERE id=$1`, cardID, amount); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO gift_card_ledger(merchant_id,card_id,kind,amount_cents,payment_id,memo) VALUES($1,$2,'refund',$3,NULL,'order refund')`, merchant, cardID, amount)
	return err
}
