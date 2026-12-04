// Package market holds the Phase 5 marketplaces: surplus food, catering/private dining/events,
// recruitment, and the supplier & equipment procurement marketplace.
package market

import (
	"context"
	"crypto/rand"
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
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/rate"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB           *db.DB
	Payments     *payment.Service
	collectLimit *rate.Limiter
}

func New(d *db.DB, p *payment.Service) *Module {
	return &Module{DB: d, Payments: p, collectLimit: rate.New(10, time.Hour)}
}

func (m *Module) Routes(r chi.Router) {
	m.surplusRoutes(r)
	m.cateringRoutes(r)
	m.recruitRoutes(r)
	m.procurementRoutes(r)
}

// ---- surplus food ----
// Merchants post discounted end-of-day offers with a limited quantity. Customers pay online and get a
// pickup code. Overselling is impossible (qty_left is decremented under a row lock); unclaimed offers
// expire and their reservations are cancelled and refunded. Surplus is food-safety sensitive, so
// offers must fall within a pickup window and cannot be priced above the original price.

func (m *Module) surplusRoutes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	s := rt.With("surplus")
	s.Tenant("GET", "/surplus/offers", auth.PermSurplus, 200, m.listOffers)
	s.Tenant("POST", "/surplus/offers", auth.PermSurplus, 201, m.createOffer)
	s.Tenant("POST", "/surplus/offers/{id}/close", auth.PermSurplus, 200, m.closeOffer)
	s.Tenant("POST", "/surplus/collect", auth.PermSurplusCollect, 200, m.collect)
	rt.Public("GET", "/public/surplus", 200, m.publicOffers)
	rt.Customer("POST", "/customer/surplus/{id}/claim", 201, m.claim)
	rt.Customer("GET", "/customer/surplus/claims", 200, m.myClaims)
	rt.Customer("POST", "/customer/surplus/claims/{id}/cancel", 200, m.cancelClaim)
}

type Offer struct {
	ID            uuid.UUID `json:"id"`
	BranchID      uuid.UUID `json:"branch_id"`
	Title         string    `json:"title"`
	Description   string    `json:"description"`
	OriginalCents int64     `json:"original_cents"`
	PriceCents    int64     `json:"price_cents"`
	QtyLeft       int       `json:"qty_left"`
	QtyTotal      int       `json:"qty_total,omitempty"`
	PickupFrom    time.Time `json:"pickup_from"`
	PickupUntil   time.Time `json:"pickup_until"`
	Restaurant    string    `json:"restaurant,omitempty"`
	Active        bool      `json:"active"`
}

func (m *Module) createOffer(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		BranchID      uuid.UUID `json:"branch_id"`
		Title         string    `json:"title"`
		Description   string    `json:"description"`
		OriginalCents int64     `json:"original_cents"`
		PriceCents    int64     `json:"price_cents"`
		Qty           int       `json:"qty"`
		PickupFrom    time.Time `json:"pickup_from"`
		PickupUntil   time.Time `json:"pickup_until"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if !id.CanBranch(in.BranchID) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	if strings.TrimSpace(in.Title) == "" || len(in.Title) > 120 || in.OriginalCents <= 0 || in.PriceCents <= 0 || in.PriceCents > in.OriginalCents || in.Qty <= 0 || in.Qty > 500 {
		return nil, httpx.BadRequest("title, original price, a price not above the original, and quantity (1-500) are required")
	}
	if !in.PickupUntil.After(in.PickupFrom) || in.PickupUntil.Sub(in.PickupFrom) > 12*time.Hour || in.PickupUntil.Before(time.Now()) {
		return nil, httpx.BadRequest("pickup window must be in the future and at most 12 hours long")
	}
	var o Offer
	err := tx.QueryRow(r.Context(), `INSERT INTO surplus_offers(merchant_id,branch_id,title,description,original_cents,price_cents,qty_total,qty_left,pickup_from,pickup_until) VALUES($1,$2,$3,$4,$5,$6,$7,$7,$8,$9)
		RETURNING id,branch_id,title,description,original_cents,price_cents,qty_left,qty_total,pickup_from,pickup_until,active`,
		id.MerchantID, in.BranchID, in.Title, in.Description, in.OriginalCents, in.PriceCents, in.Qty, in.PickupFrom, in.PickupUntil).
		Scan(&o.ID, &o.BranchID, &o.Title, &o.Description, &o.OriginalCents, &o.PriceCents, &o.QtyLeft, &o.QtyTotal, &o.PickupFrom, &o.PickupUntil, &o.Active)
	if db.IsFK(err) {
		return nil, httpx.BadRequest("unknown branch")
	}
	return o, err
}

func (m *Module) listOffers(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,branch_id,title,description,original_cents,price_cents,qty_left,qty_total,pickup_from,pickup_until,active FROM surplus_offers ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Offer, error) {
		var o Offer
		err := rs.Scan(&o.ID, &o.BranchID, &o.Title, &o.Description, &o.OriginalCents, &o.PriceCents, &o.QtyLeft, &o.QtyTotal, &o.PickupFrom, &o.PickupUntil, &o.Active)
		return o, err
	})
}

func (m *Module) closeOffer(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	oid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	tag, err := tx.Exec(r.Context(), `UPDATE surplus_offers SET active=false WHERE id=$1`, oid)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("offer")
	}
	return map[string]any{"ok": true}, nil
}

func (m *Module) publicOffers(r *http.Request, ptx pgx.Tx) (any, error) {
	rows, err := ptx.Query(r.Context(), `SELECT o.id,o.branch_id,o.title,o.description,o.original_cents,o.price_cents,o.qty_left,o.pickup_from,o.pickup_until,mc.name
		FROM surplus_offers o JOIN merchants mc ON mc.id=o.merchant_id JOIN merchant_profiles p ON p.merchant_id=mc.id
		WHERE o.active AND o.qty_left>0 AND o.pickup_until>now() AND mc.status='active' AND p.listed AND merchant_has_module(mc.id,'surplus') ORDER BY o.pickup_until LIMIT 100`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Offer, error) {
		var o Offer
		err := rs.Scan(&o.ID, &o.BranchID, &o.Title, &o.Description, &o.OriginalCents, &o.PriceCents, &o.QtyLeft, &o.PickupFrom, &o.PickupUntil, &o.Restaurant)
		o.Active = true
		return o, err
	})
}

func pickupCode() string {
	const alpha = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alpha[int(b[i])%len(alpha)]
	}
	return string(b)
}

func (m *Module) claim(r *http.Request, ptx pgx.Tx, id *httpx.Identity) (any, error) {
	oid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		ID        uuid.UUID `json:"id"`
		Qty       int       `json:"qty"`
		Method    string    `json:"method"`
		Reference string    `json:"reference"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.ID == uuid.Nil || in.Qty < 1 || in.Qty > 5 {
		return nil, httpx.BadRequest("claim id (client generated uuid) and quantity 1-5 are required")
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT merchant_id FROM surplus_offers WHERE id=$1`, oid).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("offer")
	}
	var out map[string]any
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		// Idempotent replay.
		var code string
		var amt int64
		if err := tx.QueryRow(r.Context(), `SELECT pickup_code,amount_cents FROM surplus_claims WHERE id=$1 AND customer_id=$2`, in.ID, id.CustomerID).Scan(&code, &amt); err == nil {
			out = map[string]any{"id": in.ID, "pickup_code": code, "amount_cents": amt, "replayed": true}
			return nil
		}
		var price int64
		var left int
		var active bool
		var until time.Time
		var mstatus bool
		if err := tx.QueryRow(r.Context(), `SELECT o.price_cents,o.qty_left,o.active,o.pickup_until,merchant_has_module(o.merchant_id,'surplus') FROM surplus_offers o WHERE o.id=$1 FOR UPDATE`, oid).Scan(&price, &left, &active, &until, &mstatus); err != nil {
			return httpx.NotFound("offer")
		}
		if !mstatus || !active || time.Now().After(until) {
			return httpx.Conflict("offer_closed", "this offer is no longer available")
		}
		if left < in.Qty {
			return httpx.Conflict("sold_out", "not enough portions left").With("qty_left", left)
		}
		var per int
		if err := tx.QueryRow(r.Context(), `SELECT coalesce(sum(qty),0) FROM surplus_claims WHERE offer_id=$1 AND customer_id=$2 AND status IN ('reserved','collected')`, oid, id.CustomerID).Scan(&per); err != nil {
			return err
		}
		if per+in.Qty > 5 {
			return httpx.Conflict("limit", "you can claim at most 5 portions of one offer")
		}
		total := price * int64(in.Qty)
		ref, err := m.Payments.Providers.ChargeOnline(r.Context(), in.Method, total, in.ID.String(), in.Reference)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE surplus_offers SET qty_left=qty_left-$2 WHERE id=$1`, oid, in.Qty); err != nil {
			return err
		}
		for i := 0; ; i++ { // unique-per-merchant pickup code; retry on the (unlikely) collision
			code = pickupCode()
			_, err = tx.Exec(r.Context(), `INSERT INTO surplus_claims(id,merchant_id,offer_id,customer_id,qty,amount_cents,pickup_code,method,payment_ref) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				in.ID, merchant, oid, id.CustomerID, in.Qty, total, code, in.Method, ref)
			if db.IsUnique(err, "surplus_code_uq") && i < 5 {
				continue
			}
			break
		}
		if err != nil {
			return err
		}
		if err := payment.BookLedger(r.Context(), tx, merchant, "surplus_sale", in.Method, total, "surplus claim "+in.ID.String()); err != nil {
			return err
		}
		out = map[string]any{"id": in.ID, "pickup_code": code, "amount_cents": total, "pickup_until": until}
		return nil
	})
	return out, err
}

func (m *Module) myClaims(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT c.id,o.title,mc.name,c.qty,c.amount_cents,c.status,c.pickup_code,o.pickup_until FROM surplus_claims c JOIN surplus_offers o ON o.id=c.offer_id JOIN merchants mc ON mc.id=c.merchant_id WHERE c.customer_id=$1 ORDER BY c.created_at DESC LIMIT 100`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID         uuid.UUID `json:"id"`
		Title      string    `json:"title"`
		Restaurant string    `json:"restaurant"`
		Qty        int       `json:"qty"`
		Amount     int64     `json:"amount_cents"`
		Status     string    `json:"status"`
		Code       string    `json:"pickup_code"`
		Until      time.Time `json:"pickup_until"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Title, &x.Restaurant, &x.Qty, &x.Amount, &x.Status, &x.Code, &x.Until)
		if x.Status != "reserved" {
			x.Code = ""
		}
		return x, err
	})
}

// cancelClaim refunds in full when cancelled at least 1 hour before pickup closes; the portion returns to stock.
func (m *Module) cancelClaim(r *http.Request, ptx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT merchant_id FROM surplus_claims WHERE id=$1 AND customer_id=$2`, cid, id.CustomerID).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("claim")
	}
	var out map[string]any
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		return m.refundClaim(r, tx, merchant, cid, id.CustomerID, true, &out)
	})
	return out, err
}

func (m *Module) refundClaim(r *http.Request, tx pgx.Tx, merchant, cid, customer uuid.UUID, customerInitiated bool, out *map[string]any) error {
	var status, method, ref string
	var amt int64
	var qty int
	var offer uuid.UUID
	var until time.Time
	if err := tx.QueryRow(r.Context(), `SELECT c.status,c.method,c.payment_ref,c.amount_cents,c.qty,c.offer_id,o.pickup_until FROM surplus_claims c JOIN surplus_offers o ON o.id=c.offer_id WHERE c.id=$1 FOR UPDATE OF c`, cid).Scan(&status, &method, &ref, &amt, &qty, &offer, &until); err != nil {
		return httpx.NotFound("claim")
	}
	if status == "cancelled" {
		*out = map[string]any{"ok": true}
		return nil
	}
	if status != "reserved" {
		return httpx.Conflict("not_cancellable", "this claim can no longer be cancelled")
	}
	if customerInitiated && time.Until(until) < time.Hour {
		return httpx.Conflict("too_late", "claims cannot be cancelled within an hour of the end of the pickup window")
	}
	if _, err := m.Payments.Providers.RefundOnline(r.Context(), method, cid.String(), uuid.NewString(), ref, amt); err != nil {
		return httpx.Err(502, "provider_unavailable", "could not refund right now; try again shortly")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE surplus_claims SET status='cancelled' WHERE id=$1`, cid); err != nil {
		return err
	}
	if _, err := tx.Exec(r.Context(), `UPDATE surplus_offers SET qty_left=qty_left+$2 WHERE id=$1`, offer, qty); err != nil {
		return err
	}
	if err := payment.BookLedger(r.Context(), tx, merchant, "surplus_refund", method, -amt, "surplus claim "+cid.String()); err != nil {
		return err
	}
	*out = map[string]any{"ok": true, "refunded_cents": amt}
	return nil
}

// collect marks a claim as picked up by pickup code (staff). Wrong codes are rate-limited.
func (m *Module) collect(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Code string `json:"code"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	key := "surplus:" + id.UserID.String()
	if m.collectLimit.Locked(key) {
		return nil, httpx.Err(429, "rate_limited", "too many failed attempts, try again later")
	}
	var cid uuid.UUID
	var until time.Time
	var qty int
	var title string
	err := tx.QueryRow(r.Context(), `SELECT c.id,o.pickup_until,c.qty,o.title FROM surplus_claims c JOIN surplus_offers o ON o.id=c.offer_id WHERE c.pickup_code=upper($1) AND c.status='reserved' FOR UPDATE OF c`, strings.TrimSpace(in.Code)).Scan(&cid, &until, &qty, &title)
	if errors.Is(err, pgx.ErrNoRows) {
		m.collectLimit.Fail(key)
		return nil, httpx.NotFound("pickup code")
	}
	if err != nil {
		return nil, err
	}
	if time.Now().After(until.Add(30 * time.Minute)) {
		return nil, httpx.Conflict("expired", "the pickup window has ended")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE surplus_claims SET status='collected' WHERE id=$1`, cid); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "title": title, "qty": qty}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "surplus.collect", EntityType: "surplus_claim", EntityID: cid.String()})
}

// ExpireClaims refunds customers whose pickup window ended without collection, so money is never
// kept for food that was not handed over. Runs from a periodic worker; each claim is its own transaction.
func (m *Module) ExpireClaims(ctx context.Context) (int, error) {
	rows, err := m.DB.Platform.Query(ctx, `SELECT c.id,c.merchant_id FROM surplus_claims c JOIN surplus_offers o ON o.id=c.offer_id
		WHERE c.status='reserved' AND o.pickup_until + interval '30 minutes' < now() LIMIT 200`)
	if err != nil {
		return 0, err
	}
	type cl struct{ id, merchant uuid.UUID }
	var cs []cl
	for rows.Next() {
		var c cl
		if err := rows.Scan(&c.id, &c.merchant); err != nil {
			rows.Close()
			return 0, err
		}
		cs = append(cs, c)
	}
	rows.Close()
	n := 0
	req := (&http.Request{}).WithContext(ctx)
	for _, c := range cs {
		var out map[string]any
		err := m.DB.Tenant(ctx, c.merchant, func(tx pgx.Tx) error {
			if err := m.refundClaim(req, tx, c.merchant, c.id, uuid.Nil, false, &out); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE surplus_claims SET status='expired' WHERE id=$1 AND status='cancelled'`, c.id)
			return err
		})
		if err == nil {
			n++
		}
	}
	return n, nil
}
