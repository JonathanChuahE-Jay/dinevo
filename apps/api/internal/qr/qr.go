// Package qr serves guest ordering from a table QR code (no app, no login).
//
// Trust model: the QR token only identifies a TABLE. Opening it creates/joins an
// open table session; every later call must present that session's secret
// (a capability). Customers can never choose prices, tables, branches, or payment
// methods that skip a gateway: prices come from the live menu, the branch and
// table come from the token, and only gateway-backed methods are accepted.
// Orders are placed by a synthetic system identity with the minimum permissions.
package qr

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/events"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/menu"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB       *db.DB
	Orders   *order.Service
	Payments *payment.Service
	Menu     *menu.Module
}

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	rt.Public("GET", "/qr/{token}", 200, m.open)
	rt.Public("POST", "/qr/session/{secret}/lines", 200, m.addLines)
	rt.Public("DELETE", "/qr/session/{secret}/lines/{lineId}", 200, m.removeLine)
	rt.Public("GET", "/qr/session/{secret}", 200, m.state)
	rt.Public("POST", "/qr/session/{secret}/submit", 200, m.submit)
	rt.Public("POST", "/qr/session/{secret}/pay", 200, m.pay)
	rt.Public("POST", "/qr/session/{secret}/splits", 200, m.setSplits)
	rt.Public("POST", "/qr/session/{secret}/call-staff", 200, m.callStaff)
}

var perms = []string{auth.PermOrderCreate, auth.PermOrderView, auth.PermPaymentTake}

type sess struct {
	ID, MerchantID, BranchID, TableID uuid.UUID
	OrderID                           *uuid.UUID
	Status                            string
	Secret                            string
}

func (m *Module) loadSession(ctx context.Context, tx pgx.Tx, secret string) (*sess, error) {
	q := `SELECT id,merchant_id,branch_id,table_id,order_id,status,secret FROM table_sessions WHERE secret=$1`
	var s sess
	err := tx.QueryRow(ctx, q, secret).Scan(&s.ID, &s.MerchantID, &s.BranchID, &s.TableID, &s.OrderID, &s.Status, &s.Secret)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("table session")
	}
	return &s, err
}

// scoped runs fn in the merchant's RLS scope using a system identity. It first locks the
// session row INSIDE the tenant transaction (serialising concurrent guests) and refreshes
// the session's order/status, so decisions are never made on stale data. Session lookups in
// the platform transaction are lock-free, which avoids cross-connection lock waits.
func (m *Module) scoped(ctx context.Context, s *sess, fn func(tx pgx.Tx, id *httpx.Identity) (any, error)) (any, error) {
	var out any
	err := m.DB.Tenant(ctx, s.MerchantID, func(tx pgx.Tx) error {
		if s.ID != uuid.Nil {
			if err := tx.QueryRow(ctx, `SELECT order_id,status FROM table_sessions WHERE id=$1 FOR UPDATE`, s.ID).Scan(&s.OrderID, &s.Status); err != nil {
				return err
			}
		}
		var e error
		out, e = fn(tx, httpx.SystemIdentity(s.MerchantID, perms...))
		return e
	})
	return out, err
}

type OpenResp struct {
	Secret     string           `json:"session_secret"`
	Restaurant string           `json:"restaurant"`
	Branch     string           `json:"branch"`
	Table      string           `json:"table"`
	Currency   string           `json:"currency"`
	TaxLabel   string           `json:"tax_label"`
	Menu       *menu.BranchMenu `json:"menu"`
	Accepting  bool             `json:"accepting_orders"`
}

func (m *Module) open(r *http.Request, tx pgx.Tx) (any, error) {
	token := web.Param(r, "token")
	var tableID, branchID, merchantID uuid.UUID
	var tname, bname, mname, cur, taxLabel, mstatus string
	var active bool
	err := tx.QueryRow(r.Context(), `SELECT t.id,t.branch_id,t.merchant_id,t.name,b.name,m.name,b.currency,b.tax_label,m.status,(t.active AND b.active)
		FROM dining_tables t JOIN branches b ON b.id=t.branch_id JOIN merchants m ON m.id=t.merchant_id WHERE t.qr_token=$1`, token).
		Scan(&tableID, &branchID, &merchantID, &tname, &bname, &mname, &cur, &taxLabel, &mstatus, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("table")
	}
	if err != nil {
		return nil, err
	}
	if mstatus != "active" {
		return nil, httpx.NotFound("restaurant")
	}
	var hasQR bool
	if err := tx.QueryRow(r.Context(), `SELECT merchant_has_module($1,'qr')`, merchantID).Scan(&hasQR); err != nil {
		return nil, err
	}
	if !hasQR {
		return nil, httpx.NotFound("restaurant") // QR ordering not enabled: look identical to an unknown table
	}
	var secret string
	err = tx.QueryRow(r.Context(), `SELECT secret FROM table_sessions WHERE table_id=$1 AND status='open'`, tableID).Scan(&secret)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(r.Context(), `INSERT INTO table_sessions(merchant_id,branch_id,table_id) VALUES($1,$2,$3)
			ON CONFLICT (table_id) WHERE status='open' DO UPDATE SET status=table_sessions.status RETURNING secret`, merchantID, branchID, tableID).Scan(&secret)
	}
	if err != nil {
		return nil, err
	}
	out := OpenResp{Secret: secret, Restaurant: mname, Branch: bname, Table: tname, Currency: cur, TaxLabel: taxLabel, Accepting: active}
	// Reading the menu needs the tenant scope.
	_, err = m.scoped(r.Context(), &sess{MerchantID: merchantID, ID: uuid.Nil}, func(t pgx.Tx, id *httpx.Identity) (any, error) {
		bm, err := m.Menu.LoadBranchMenu(r.Context(), t, branchID)
		out.Menu = bm
		return nil, err
	})
	return out, err
}

type lineReq struct {
	Lines []order.LineInput `json:"lines"`
}

// addLines adds items to the shared cart: a DRAFT order owned by the session.
func (m *Module) addLines(r *http.Request, tx pgx.Tx) (any, error) {
	var in lineReq
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	s, err := m.loadSession(r.Context(), tx, web.Param(r, "secret"))
	if err != nil {
		return nil, err
	}
	for i := range in.Lines {
		in.Lines[i].ExpectedUnitPriceCents = nil // never trust client prices
		if len(in.Lines[i].Note) > 120 {
			return nil, httpx.BadRequest("note too long")
		}
	}
	if len(in.Lines) == 0 || len(in.Lines) > 30 {
		return nil, httpx.BadRequest("1-30 lines per request")
	}
	return m.scoped(r.Context(), s, func(t pgx.Tx, id *httpx.Identity) (any, error) {
		if s.Status != "open" {
			return nil, httpx.Conflict("session_closed", "this table session has ended; scan the QR again")
		}
		if s.OrderID == nil {
			oid := uuid.New()
			o, _, err := m.Orders.Create(r.Context(), t, id, order.CreateInput{ID: oid, BranchID: s.BranchID, Type: "dine_in", TableID: &s.TableID, Lines: in.Lines, Source: "qr"}, order.Opts{})
			if err != nil {
				return nil, err
			}
			if _, err := t.Exec(r.Context(), `UPDATE table_sessions SET order_id=$2 WHERE id=$1`, s.ID, oid); err != nil {
				return nil, err
			}
			return m.view(r.Context(), t, o.ID)
		}
		o, err := m.Orders.Get(r.Context(), t, *s.OrderID, false)
		if err != nil {
			return nil, err
		}
		if o.Status != order.StDraft {
			// Already sent to the kitchen: extra rounds are added and fired immediately.
			if _, err := m.Orders.AddLines(r.Context(), t, id, o.ID, in.Lines, order.Opts{}); err != nil {
				return nil, err
			}
		} else if _, err := m.Orders.AddLines(r.Context(), t, id, o.ID, in.Lines, order.Opts{}); err != nil {
			return nil, err
		}
		return m.view(r.Context(), t, o.ID)
	})
}

func (m *Module) removeLine(r *http.Request, tx pgx.Tx) (any, error) {
	s, err := m.loadSession(r.Context(), tx, web.Param(r, "secret"))
	if err != nil {
		return nil, err
	}
	lid, err := web.ID(r, "lineId")
	if err != nil {
		return nil, err
	}
	return m.scoped(r.Context(), s, func(t pgx.Tx, id *httpx.Identity) (any, error) {
		if s.OrderID == nil {
			return nil, httpx.NotFound("order")
		}
		o, err := m.Orders.Get(r.Context(), t, *s.OrderID, false)
		if err != nil {
			return nil, err
		}
		// Guests may only edit the draft cart; once sent, staff must void items.
		if o.Status != order.StDraft {
			return nil, httpx.Forbidden("this item was already sent to the kitchen; ask staff")
		}
		if _, err := m.Orders.CancelLine(r.Context(), t, id, o.ID, lid, ""); err != nil {
			return nil, err
		}
		return m.view(r.Context(), t, o.ID)
	})
}

// GuestOrder is the guest-visible projection of an order (no internal fields).
type GuestOrder struct {
	ID            uuid.UUID        `json:"id"`
	Status        string           `json:"status"`
	OrderNo       *int             `json:"order_no,omitempty"`
	Lines         []order.Line     `json:"lines"`
	SubtotalCents int64            `json:"subtotal_cents"`
	ServiceCents  int64            `json:"service_charge_cents"`
	TaxCents      int64            `json:"tax_cents"`
	RoundingCents int64            `json:"rounding_cents"`
	DiscountCents int64            `json:"discount_cents"`
	TotalCents    int64            `json:"total_cents"`
	PaidCents     int64            `json:"paid_cents"`
	BalanceCents  int64            `json:"balance_cents"`
	Splits        []map[string]any `json:"splits"`
}

func (m *Module) view(ctx context.Context, t pgx.Tx, oid uuid.UUID) (any, error) {
	o, err := m.Orders.Get(ctx, t, oid, false)
	if err != nil {
		return nil, err
	}
	g := GuestOrder{ID: o.ID, Status: o.Status, OrderNo: o.OrderNo, Lines: o.Lines, SubtotalCents: o.SubtotalCents, ServiceCents: o.ServiceChargeCents,
		TaxCents: o.TaxCents, RoundingCents: o.RoundingCents, DiscountCents: o.DiscountCents, TotalCents: o.TotalCents, PaidCents: o.PaidCents - o.RefundedCents, BalanceCents: o.BalanceCents, Splits: []map[string]any{}}
	rows, err := t.Query(ctx, `SELECT id,label,amount_cents,payment_id IS NOT NULL FROM split_shares WHERE order_id=$1 ORDER BY created_at`, oid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var label string
		var amt int64
		var paid bool
		if err := rows.Scan(&id, &label, &amt, &paid); err != nil {
			return nil, err
		}
		g.Splits = append(g.Splits, map[string]any{"id": id, "label": label, "amount_cents": amt, "paid": paid})
	}
	return g, rows.Err()
}

func (m *Module) state(r *http.Request, tx pgx.Tx) (any, error) {
	s, err := m.loadSession(r.Context(), tx, web.Param(r, "secret"))
	if err != nil {
		return nil, err
	}
	o, err := m.scoped(r.Context(), s, func(t pgx.Tx, id *httpx.Identity) (any, error) {
		if s.OrderID == nil {
			return nil, nil
		}
		return m.view(r.Context(), t, *s.OrderID)
	})
	return map[string]any{"status": s.Status, "order": o}, err
}

// submit sends the cart to the kitchen (draft -> placed).
func (m *Module) submit(r *http.Request, tx pgx.Tx) (any, error) {
	s, err := m.loadSession(r.Context(), tx, web.Param(r, "secret"))
	if err != nil {
		return nil, err
	}
	return m.scoped(r.Context(), s, func(t pgx.Tx, id *httpx.Identity) (any, error) {
		if s.OrderID == nil {
			return nil, httpx.BadRequest("your cart is empty")
		}
		if _, err := m.Orders.Place(r.Context(), t, id, *s.OrderID); err != nil {
			return nil, err
		}
		return m.view(r.Context(), t, *s.OrderID)
	})
}

type payReq struct {
	ID          uuid.UUID  `json:"id"` // client-generated idempotency id
	Method      string     `json:"method"`
	AmountCents int64      `json:"amount_cents"`
	SplitID     *uuid.UUID `json:"split_id"`
	Reference   string     `json:"reference"`
}

// pay takes an online payment (whole bill, remaining balance, or one split share).
func (m *Module) pay(r *http.Request, tx pgx.Tx) (any, error) {
	var in payReq
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	s, err := m.loadSession(r.Context(), tx, web.Param(r, "secret"))
	if err != nil {
		return nil, err
	}
	if !payment.OnlineMethods[in.Method] || !m.Payments.Providers.IsGateway(in.Method) {
		return nil, httpx.BadRequest("choose an online payment method; to pay with cash, ask staff")
	}
	return m.scoped(r.Context(), s, func(t pgx.Tx, id *httpx.Identity) (any, error) {
		if s.OrderID == nil {
			return nil, httpx.BadRequest("nothing to pay")
		}
		o, err := m.Orders.Get(r.Context(), t, *s.OrderID, true)
		if err != nil {
			return nil, err
		}
		if o.Status == order.StDraft {
			return nil, httpx.Conflict("not_submitted", "send your order to the kitchen before paying")
		}
		amount := in.AmountCents
		if in.SplitID != nil {
			var amt int64
			var paidBy *uuid.UUID
			if err := t.QueryRow(r.Context(), `SELECT amount_cents,payment_id FROM split_shares WHERE id=$1 AND order_id=$2 FOR UPDATE`, *in.SplitID, o.ID).Scan(&amt, &paidBy); err != nil {
				return nil, httpx.NotFound("split")
			}
			if paidBy != nil {
				if *paidBy == in.ID {
					return m.view(r.Context(), t, o.ID) // idempotent replay
				}
				return nil, httpx.Conflict("split_paid", "this share is already paid")
			}
			amount = amt
		} else if amount == 0 {
			amount = o.BalanceCents
		}
		p, _, err := m.Payments.Take(r.Context(), t, id, o.ID, payment.TakeInput{ID: in.ID, Method: in.Method, AmountCents: amount, Reference: in.Reference}, false)
		if err != nil {
			return nil, err
		}
		if in.SplitID != nil && p.Status == "captured" {
			if _, err := t.Exec(r.Context(), `UPDATE split_shares SET payment_id=$2 WHERE id=$1 AND payment_id IS NULL`, *in.SplitID, p.ID); err != nil {
				return nil, err
			}
		}
		out, err := m.view(r.Context(), t, o.ID)
		return map[string]any{"payment_status": p.Status, "failure": p.Failure, "order": out}, err
	})
}

type splitReq struct {
	Mode    string   `json:"mode"` // equal | custom
	Ways    int      `json:"ways"`
	Labels  []string `json:"labels"`
	Amounts []int64  `json:"amounts_cents"`
}

// setSplits divides the unpaid balance into shares (equal or custom). Re-splitting is
// only allowed while no share has been paid.
func (m *Module) setSplits(r *http.Request, tx pgx.Tx) (any, error) {
	var in splitReq
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	s, err := m.loadSession(r.Context(), tx, web.Param(r, "secret"))
	if err != nil {
		return nil, err
	}
	return m.scoped(r.Context(), s, func(t pgx.Tx, id *httpx.Identity) (any, error) {
		if s.OrderID == nil {
			return nil, httpx.BadRequest("nothing to split")
		}
		o, err := m.Orders.Get(r.Context(), t, *s.OrderID, true)
		if err != nil {
			return nil, err
		}
		if o.Status == order.StDraft {
			return nil, httpx.Conflict("not_submitted", "send your order before splitting the bill")
		}
		var paidShares int
		if err := t.QueryRow(r.Context(), `SELECT count(*) FROM split_shares WHERE order_id=$1 AND payment_id IS NOT NULL`, o.ID).Scan(&paidShares); err != nil {
			return nil, err
		}
		if paidShares > 0 {
			return nil, httpx.Conflict("split_locked", "a share was already paid; remaining balance can be paid in full")
		}
		balance := o.BalanceCents
		if balance <= 0 {
			return nil, httpx.Conflict("nothing_due", "nothing left to pay")
		}
		shares, err := ComputeSplits(balance, in.Mode, in.Ways, in.Amounts)
		if err != nil {
			return nil, err
		}
		if _, err := t.Exec(r.Context(), `DELETE FROM split_shares WHERE order_id=$1`, o.ID); err != nil {
			return nil, err
		}
		for i, a := range shares {
			label := "Share " + string(rune('A'+i))
			if i < len(in.Labels) && strings.TrimSpace(in.Labels[i]) != "" {
				label = strings.TrimSpace(in.Labels[i])
			}
			if _, err := t.Exec(r.Context(), `INSERT INTO split_shares(merchant_id,order_id,label,amount_cents) VALUES($1,$2,$3,$4)`, s.MerchantID, o.ID, label, a); err != nil {
				return nil, err
			}
		}
		return m.view(r.Context(), t, o.ID)
	})
}

// ComputeSplits divides total into shares that always sum exactly to total.
func ComputeSplits(total int64, mode string, ways int, custom []int64) ([]int64, error) {
	switch mode {
	case "equal":
		if ways < 2 || ways > 20 {
			return nil, httpx.BadRequest("ways must be 2-20")
		}
		base, rem := total/int64(ways), total%int64(ways)
		out := make([]int64, ways)
		for i := range out {
			out[i] = base
			if int64(i) < rem {
				out[i]++
			}
			if out[i] <= 0 {
				return nil, httpx.BadRequest("amount too small to split that many ways")
			}
		}
		return out, nil
	case "custom":
		var sum int64
		if len(custom) < 2 || len(custom) > 20 {
			return nil, httpx.BadRequest("2-20 shares required")
		}
		for _, a := range custom {
			if a <= 0 {
				return nil, httpx.BadRequest("every share must be positive")
			}
			sum += a
		}
		if sum != total {
			return nil, httpx.BadRequest("shares must add up to the amount due").With("due_cents", total)
		}
		return custom, nil
	}
	return nil, httpx.BadRequest("mode must be equal or custom")
}

// callStaff raises a call-staff event for the floor (rate-limited by a 60s per-table cooldown).
func (m *Module) callStaff(r *http.Request, tx pgx.Tx) (any, error) {
	s, err := m.loadSession(r.Context(), tx, web.Param(r, "secret"))
	if err != nil {
		return nil, err
	}
	return m.scoped(r.Context(), s, func(t pgx.Tx, id *httpx.Identity) (any, error) {
		var recent bool
		if err := t.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM audit_log WHERE action='qr.call_staff' AND entity_id=$1 AND created_at > now() - interval '60 seconds')`, s.TableID.String()).Scan(&recent); err != nil {
			return nil, err
		}
		if recent {
			return map[string]any{"ok": true, "throttled": true}, nil
		}
		if _, err := t.Exec(r.Context(), `INSERT INTO audit_log(merchant_id,action,entity_type,entity_id) VALUES($1,'qr.call_staff','table',$2)`, s.MerchantID, s.TableID.String()); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, events.Notify(r.Context(), t, events.Event{MerchantID: s.MerchantID, BranchID: s.BranchID, Kind: "table.call"})
	})
}

// CloseSessionsForOrder ends the table session when its order completes (wired as an order hook).
func CloseSessionsForOrder(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE table_sessions SET status='closed', closed_at=now() WHERE order_id=$1 AND status='open'`, orderID)
	return err
}

var _ = time.Now
