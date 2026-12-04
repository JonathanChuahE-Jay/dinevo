// Package reporting serves sales and inventory reports computed from the
// append-only ledger and order history, with CSV export.
package reporting

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/clock"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

type Module struct{ DB *db.DB }

func (m *Module) Routes(r chi.Router) {
	h := func(f func(http.ResponseWriter, *http.Request) error) http.Handler { return httpx.Handler(f) }
	r.Method("GET", "/reports/sales", h(m.sales))
	r.Method("GET", "/reports/top-items", h(m.topItems))
	r.Method("GET", "/reports/ledger", h(m.ledger))
}

type SalesRow struct {
	Day           string `json:"day"`
	Orders        int    `json:"orders"`
	SubtotalCents int64  `json:"subtotal_cents"`
	DiscountCents int64  `json:"discount_cents"`
	ServiceCents  int64  `json:"service_charge_cents"`
	TaxCents      int64  `json:"tax_cents"`
	RoundingCents int64  `json:"rounding_cents"`
	TotalCents    int64  `json:"total_cents"`
	PaidCents     int64  `json:"paid_cents"`
	RefundedCents int64  `json:"refunded_cents"`
	NetCents      int64  `json:"net_cents"`
}

type rng struct {
	branch   *uuid.UUID
	from, to string
}

func parseRange(r *http.Request, id *httpx.Identity) (rng, error) {
	var x rng
	q := r.URL.Query()
	if b := q.Get("branch_id"); b != "" {
		u, err := httpx.ParseUUID(b, "branch_id")
		if err != nil {
			return x, err
		}
		x.branch = &u
	}
	if id.BranchID != nil { // branch-scoped users only see their own branch
		if x.branch != nil && *x.branch != *id.BranchID {
			return x, httpx.Forbidden("no access to this branch")
		}
		x.branch = id.BranchID
	}
	today := clock.Today()
	x.from, x.to = q.Get("from"), q.Get("to")
	if x.from == "" {
		x.from = clock.Now().AddDate(0, 0, -29).Format("2006-01-02")
	}
	if x.to == "" {
		x.to = today
	}
	for _, d := range []string{x.from, x.to} {
		if _, err := time.Parse("2006-01-02", d); err != nil {
			return x, httpx.BadRequest("dates must be YYYY-MM-DD")
		}
	}
	return x, nil
}

func (m *Module) sales(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermReports)
	if err != nil {
		return err
	}
	x, err := parseRange(r, id)
	if err != nil {
		return err
	}
	out := []SalesRow{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		// Sales = orders that were paid (completed or placed with payments); voided/cancelled orders carry no money.
		rows, err := tx.Query(r.Context(), `SELECT business_day::text, count(*), sum(subtotal_cents), sum(discount_cents), sum(service_charge_cents),
			sum(tax_cents), sum(rounding_cents), sum(total_cents), sum(paid_cents), sum(refunded_cents)
			FROM orders WHERE business_day BETWEEN $1::date AND $2::date AND status NOT IN ('draft','cancelled','void')
			AND ($3::uuid IS NULL OR branch_id=$3) GROUP BY 1 ORDER BY 1`, x.from, x.to, x.branch)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s SalesRow
			if err := rows.Scan(&s.Day, &s.Orders, &s.SubtotalCents, &s.DiscountCents, &s.ServiceCents, &s.TaxCents, &s.RoundingCents, &s.TotalCents, &s.PaidCents, &s.RefundedCents); err != nil {
				return err
			}
			s.NetCents = s.PaidCents - s.RefundedCents
			out = append(out, s)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	if r.URL.Query().Get("format") == "csv" {
		return writeCSV(w, "sales.csv", []string{"day", "orders", "subtotal", "discount", "service_charge", "tax", "rounding", "total", "paid", "refunded", "net"},
			func(emit func(...string)) {
				for _, s := range out {
					emit(s.Day, itoa(int64(s.Orders)), money(s.SubtotalCents), money(s.DiscountCents), money(s.ServiceCents), money(s.TaxCents), money(s.RoundingCents), money(s.TotalCents), money(s.PaidCents), money(s.RefundedCents), money(s.NetCents))
				}
			})
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) topItems(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermReports)
	if err != nil {
		return err
	}
	x, err := parseRange(r, id)
	if err != nil {
		return err
	}
	type row struct {
		Name         string `json:"name"`
		Qty          int64  `json:"qty"`
		RevenueCents int64  `json:"revenue_cents"`
	}
	out := []row{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT l.name, sum(l.qty), sum(l.line_total_cents) FROM order_lines l JOIN orders o ON o.id=l.order_id
			WHERE o.business_day BETWEEN $1::date AND $2::date AND o.status NOT IN ('draft','cancelled','void') AND l.status<>'cancelled'
			AND ($3::uuid IS NULL OR o.branch_id=$3) GROUP BY l.name ORDER BY 3 DESC LIMIT 50`, x.from, x.to, x.branch)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v row
			if err := rows.Scan(&v.Name, &v.Qty, &v.RevenueCents); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

// ledger exports the raw append-only money movements for accounting.
func (m *Module) ledger(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermReports)
	if err != nil {
		return err
	}
	x, err := parseRange(r, id)
	if err != nil {
		return err
	}
	type row struct {
		ID      int64      `json:"id"`
		At      time.Time  `json:"created_at"`
		Type    string     `json:"entry_type"`
		Method  string     `json:"method"`
		Amount  int64      `json:"amount_cents"`
		OrderID *uuid.UUID `json:"order_id"`
		Memo    string     `json:"memo"`
	}
	out := []row{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		// A ledger day is the BRANCH's local day (a payment at 00:30 Malaysian time belongs to the new day).
		rows, err := tx.Query(r.Context(), `SELECT l.id,l.created_at,l.entry_type,l.method,l.amount_cents,l.order_id,l.memo FROM ledger_entries l JOIN branches b ON b.id=l.branch_id
			WHERE (l.created_at AT TIME ZONE b.timezone)::date BETWEEN $1::date AND $2::date AND ($3::uuid IS NULL OR l.branch_id=$3) ORDER BY l.id`, x.from, x.to, x.branch)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v row
			if err := rows.Scan(&v.ID, &v.At, &v.Type, &v.Method, &v.Amount, &v.OrderID, &v.Memo); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	if r.URL.Query().Get("format") == "csv" {
		return writeCSV(w, "ledger.csv", []string{"id", "time", "type", "method", "amount", "order_id", "memo"}, func(emit func(...string)) {
			for _, v := range out {
				oid := ""
				if v.OrderID != nil {
					oid = v.OrderID.String()
				}
				emit(itoa(v.ID), v.At.Format(time.RFC3339), v.Type, v.Method, money(v.Amount), oid, v.Memo)
			}
		})
	}
	httpx.JSON(w, 200, out)
	return nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func money(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return sign + strconv.FormatInt(c/100, 10) + "." + pad2(c%100)
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

// csvSafe neutralises spreadsheet formula injection in user-controlled text.
func csvSafe(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '@' || s[0] == '\t' || s[0] == '\r') {
		return "'" + s
	}
	return s
}

func writeCSV(w http.ResponseWriter, name string, header []string, fill func(emit func(...string))) error {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	cw := csv.NewWriter(w)
	_ = cw.Write(header)
	fill(func(cols ...string) {
		for i := range cols {
			cols[i] = csvSafe(cols[i])
		}
		_ = cw.Write(cols)
	})
	cw.Flush()
	return cw.Error()
}
