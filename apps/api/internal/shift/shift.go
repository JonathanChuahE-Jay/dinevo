// Package shift handles cashier shifts and cash-drawer reconciliation.
package shift

import (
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
)

type Module struct{ DB *db.DB }

func (m *Module) Routes(r chi.Router) {
	h := func(f func(http.ResponseWriter, *http.Request) error) http.Handler { return httpx.Handler(f) }
	r.Method("GET", "/branches/{id}/shifts", h(m.list))
	r.Method("GET", "/branches/{id}/shifts/current", h(m.current))
	r.Method("POST", "/branches/{id}/shifts", h(m.open))
	r.Method("POST", "/shifts/{id}/close", h(m.closeShift))
	r.Method("GET", "/shifts/{id}/summary", h(m.summary))
}

type Shift struct {
	ID                uuid.UUID  `json:"id"`
	BranchID          uuid.UUID  `json:"branch_id"`
	OpenedBy          uuid.UUID  `json:"opened_by"`
	OpenedAt          time.Time  `json:"opened_at"`
	OpeningFloatCents int64      `json:"opening_float_cents"`
	Status            string     `json:"status"`
	ClosedAt          *time.Time `json:"closed_at,omitempty"`
	ExpectedCashCents *int64     `json:"expected_cash_cents,omitempty"`
	CountedCashCents  *int64     `json:"counted_cash_cents,omitempty"`
	VarianceCents     *int64     `json:"variance_cents,omitempty"`
	Note              string     `json:"note"`
}

const cols = `id,branch_id,opened_by,opened_at,opening_float_cents,status,closed_at,expected_cash_cents,counted_cash_cents,variance_cents,note`

func scan(row pgx.Row) (Shift, error) {
	var s Shift
	err := row.Scan(&s.ID, &s.BranchID, &s.OpenedBy, &s.OpenedAt, &s.OpeningFloatCents, &s.Status, &s.ClosedAt, &s.ExpectedCashCents, &s.CountedCashCents, &s.VarianceCents, &s.Note)
	return s, err
}

func (m *Module) branch(r *http.Request) (*httpx.Identity, uuid.UUID, error) {
	id, err := httpx.RequireTenant(r, auth.PermShiftManage)
	if err != nil {
		return nil, uuid.Nil, err
	}
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return nil, uuid.Nil, err
	}
	if !id.CanBranch(bid) {
		return nil, uuid.Nil, httpx.Forbidden("no access to this branch")
	}
	return id, bid, nil
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) error {
	id, bid, err := m.branch(r)
	if err != nil {
		return err
	}
	out := []Shift{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT `+cols+` FROM shifts WHERE branch_id=$1 ORDER BY opened_at DESC LIMIT 100`, bid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			s, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, s)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) current(w http.ResponseWriter, r *http.Request) error {
	id, bid, err := m.branch(r)
	if err != nil {
		return err
	}
	var s Shift
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) (e error) {
		s, e = scan(tx.QueryRow(r.Context(), `SELECT `+cols+` FROM shifts WHERE branch_id=$1 AND opened_by=$2 AND status='open'`, bid, id.MembershipID))
		return
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.JSON(w, 200, map[string]any{"shift": nil})
		return nil
	}
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"shift": s})
	return nil
}

func (m *Module) open(w http.ResponseWriter, r *http.Request) error {
	id, bid, err := m.branch(r)
	if err != nil {
		return err
	}
	var in struct {
		OpeningFloatCents int64 `json:"opening_float_cents"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.OpeningFloatCents < 0 {
		return httpx.BadRequest("opening float must be non-negative")
	}
	var s Shift
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		// Re-opening is idempotent: return the shift that is already open.
		ex, err := scan(tx.QueryRow(r.Context(), `SELECT `+cols+` FROM shifts WHERE branch_id=$1 AND opened_by=$2 AND status='open'`, bid, id.MembershipID))
		if err == nil {
			s = ex
			return nil
		}
		s, err = scan(tx.QueryRow(r.Context(), `INSERT INTO shifts(merchant_id,branch_id,opened_by,opening_float_cents) VALUES($1,$2,$3,$4) RETURNING `+cols,
			id.MerchantID, bid, id.MembershipID, in.OpeningFloatCents))
		if db.IsFK(err) {
			return httpx.BadRequest("unknown branch")
		}
		if err != nil {
			return err
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "shift.open", EntityType: "shift", EntityID: s.ID.String(), After: s})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, s)
	return nil
}

type Summary struct {
	Shift          Shift            `json:"shift"`
	OrdersCount    int              `json:"orders_count"`
	SalesCents     int64            `json:"sales_cents"`
	RefundsCents   int64            `json:"refunds_cents"`
	NetCents       int64            `json:"net_cents"`
	ByMethod       map[string]int64 `json:"by_method"`
	CashSalesCents int64            `json:"cash_sales_cents"`
	CashRefunds    int64            `json:"cash_refunds_cents"`
	ExpectedCash   int64            `json:"expected_cash_cents"`
}

func buildSummary(r *http.Request, tx pgx.Tx, sid uuid.UUID) (*Summary, error) {
	s, err := scan(tx.QueryRow(r.Context(), `SELECT `+cols+` FROM shifts WHERE id=$1`, sid))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("shift")
	}
	if err != nil {
		return nil, err
	}
	out := &Summary{Shift: s, ByMethod: map[string]int64{}}
	rows, err := tx.Query(r.Context(), `SELECT method, entry_type, coalesce(sum(amount_cents),0) FROM ledger_entries WHERE shift_id=$1 AND entry_type IN ('payment','refund') GROUP BY 1,2`, sid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var method, typ string
		var sum int64
		if err := rows.Scan(&method, &typ, &sum); err != nil {
			rows.Close()
			return nil, err
		}
		out.ByMethod[method] += sum
		if typ == "payment" {
			out.SalesCents += sum
			if method == "cash" {
				out.CashSalesCents += sum
			}
		} else {
			out.RefundsCents += -sum
			if method == "cash" {
				out.CashRefunds += -sum
			}
		}
	}
	rows.Close()
	out.NetCents = out.SalesCents - out.RefundsCents
	if err := tx.QueryRow(r.Context(), `SELECT count(DISTINCT order_id) FROM ledger_entries WHERE shift_id=$1 AND entry_type='payment'`, sid).Scan(&out.OrdersCount); err != nil {
		return nil, err
	}
	out.ExpectedCash = s.OpeningFloatCents + out.CashSalesCents - out.CashRefunds
	return out, nil
}

func (m *Module) summary(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermShiftManage)
	if err != nil {
		return err
	}
	sid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "shift id")
	if err != nil {
		return err
	}
	var s *Summary
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) (e error) {
		s, e = buildSummary(r, tx, sid)
		if e == nil && !id.CanBranch(s.Shift.BranchID) {
			e = httpx.Forbidden("no access to this branch")
		}
		return
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, s)
	return nil
}

// closeShift reconciles the drawer. Cashiers can close their own shift; closing
// someone else's needs reports.view (manager).
func (m *Module) closeShift(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermShiftManage)
	if err != nil {
		return err
	}
	sid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "shift id")
	if err != nil {
		return err
	}
	var in struct {
		CountedCashCents int64  `json:"counted_cash_cents"`
		Note             string `json:"note"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.CountedCashCents < 0 {
		return httpx.BadRequest("counted cash must be non-negative")
	}
	var out *Summary
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var status string
		var opener, branch uuid.UUID
		if err := tx.QueryRow(r.Context(), `SELECT status,opened_by,branch_id FROM shifts WHERE id=$1 FOR UPDATE`, sid).Scan(&status, &opener, &branch); err != nil {
			return httpx.NotFound("shift")
		}
		if !id.CanBranch(branch) {
			return httpx.Forbidden("no access to this branch")
		}
		if opener != id.MembershipID && !id.Can(auth.PermReports) {
			return httpx.Forbidden("only the shift owner or a manager can close this shift")
		}
		if status == "closed" {
			s, err := buildSummary(r, tx, sid)
			out = s
			return err
		}
		s, err := buildSummary(r, tx, sid)
		if err != nil {
			return err
		}
		variance := in.CountedCashCents - s.ExpectedCash
		if _, err := tx.Exec(r.Context(), `UPDATE shifts SET status='closed',closed_by=$2,closed_at=now(),expected_cash_cents=$3,counted_cash_cents=$4,variance_cents=$5,note=$6 WHERE id=$1`,
			sid, id.MembershipID, s.ExpectedCash, in.CountedCashCents, variance, strings.TrimSpace(in.Note)); err != nil {
			return err
		}
		out, err = buildSummary(r, tx, sid)
		if err != nil {
			return err
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "shift.close", EntityType: "shift", EntityID: sid.String(),
			After: map[string]any{"expected": s.ExpectedCash, "counted": in.CountedCashCents, "variance": variance}})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}
