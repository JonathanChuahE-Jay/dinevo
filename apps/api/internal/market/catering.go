package market

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// Catering, private dining and event bookings: customers request an event for N guests, the
// restaurant replies with a quote, and the customer accepts by paying a deposit through the gateway.
// Deposit policy: refunded in full if the restaurant declines or cancels, or if the customer cancels at
// least 7 days before the event; otherwise forfeited.

func (m *Module) cateringRoutes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	c := rt.With("catering")
	c.Tenant("GET", "/catering/packages", auth.PermCatering, 200, m.listPackages)
	c.Tenant("POST", "/catering/packages", auth.PermCatering, 201, m.createPackage)
	c.Tenant("GET", "/catering/requests", auth.PermCatering, 200, m.listRequests)
	c.Tenant("POST", "/catering/requests/{id}/quote", auth.PermCatering, 200, m.quote)
	c.Tenant("POST", "/catering/requests/{id}/decline", auth.PermCatering, 200, m.decline)
	c.Tenant("POST", "/catering/requests/{id}/complete", auth.PermCatering, 200, m.complete)
	rt.Public("GET", "/public/restaurants/{id}/catering", 200, m.publicPackages)
	rt.Customer("POST", "/customer/catering/requests", 201, m.request)
	rt.Customer("GET", "/customer/catering/requests", 200, m.myRequests)
	rt.Customer("POST", "/customer/catering/requests/{id}/accept", 200, m.accept)
	rt.Customer("POST", "/customer/catering/requests/{id}/cancel", 200, m.cancelReq)
}

type Package struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	PerHead     int64     `json:"price_per_head_cents"`
	MinPax      int       `json:"min_pax"`
	MaxPax      int       `json:"max_pax"`
	LeadDays    int       `json:"lead_days"`
	Active      bool      `json:"active"`
}

func (m *Module) listPackages(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,name,description,price_per_head_cents,min_pax,max_pax,lead_days,active FROM catering_packages ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Package, error) {
		var p Package
		err := rs.Scan(&p.ID, &p.Name, &p.Description, &p.PerHead, &p.MinPax, &p.MaxPax, &p.LeadDays, &p.Active)
		return p, err
	})
}

func (m *Module) createPackage(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Package
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.MinPax == 0 {
		in.MinPax = 10
	}
	if in.MaxPax == 0 {
		in.MaxPax = 500
	}
	if strings.TrimSpace(in.Name) == "" || in.PerHead <= 0 || in.MinPax < 1 || in.MaxPax < in.MinPax || in.LeadDays < 0 {
		return nil, httpx.BadRequest("name, price per head and valid pax limits are required")
	}
	err := tx.QueryRow(r.Context(), `INSERT INTO catering_packages(merchant_id,name,description,price_per_head_cents,min_pax,max_pax,lead_days) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id,active`,
		id.MerchantID, in.Name, in.Description, in.PerHead, in.MinPax, in.MaxPax, in.LeadDays).Scan(&in.ID, &in.Active)
	return in, err
}

func (m *Module) publicPackages(r *http.Request, ptx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT b.merchant_id FROM branches b JOIN merchants mc ON mc.id=b.merchant_id JOIN merchant_profiles p ON p.merchant_id=mc.id WHERE b.id=$1 AND mc.status='active' AND p.listed AND merchant_has_module(mc.id,'catering')`, bid).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("restaurant")
	}
	var out []Package
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id,name,description,price_per_head_cents,min_pax,max_pax,lead_days,active FROM catering_packages WHERE active ORDER BY price_per_head_cents`)
		if err != nil {
			return err
		}
		out, err = web.Collect(rows, func(rs pgx.Rows) (Package, error) {
			var p Package
			err := rs.Scan(&p.ID, &p.Name, &p.Description, &p.PerHead, &p.MinPax, &p.MaxPax, &p.LeadDays, &p.Active)
			return p, err
		})
		return err
	})
	if out == nil {
		out = []Package{}
	}
	return out, err
}

type Req struct {
	ID           uuid.UUID  `json:"id"`
	Kind         string     `json:"kind"`
	PackageID    *uuid.UUID `json:"package_id"`
	EventAt      time.Time  `json:"event_at"`
	Pax          int        `json:"pax"`
	ContactName  string     `json:"contact_name"`
	ContactPhone string     `json:"contact_phone,omitempty"`
	Notes        string     `json:"notes"`
	QuoteCents   *int64     `json:"quote_cents"`
	DepositCents int64      `json:"deposit_cents"`
	DepositState string     `json:"deposit_status"`
	Status       string     `json:"status"`
	Restaurant   string     `json:"restaurant,omitempty"`
}

const reqCols = `id,kind,package_id,event_at,pax,contact_name,contact_phone,notes,quote_cents,deposit_cents,deposit_status,status`

func scanReq(rs pgx.Rows) (Req, error) {
	var x Req
	err := rs.Scan(&x.ID, &x.Kind, &x.PackageID, &x.EventAt, &x.Pax, &x.ContactName, &x.ContactPhone, &x.Notes, &x.QuoteCents, &x.DepositCents, &x.DepositState, &x.Status)
	return x, err
}

func (m *Module) request(r *http.Request, ptx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		BranchID     uuid.UUID  `json:"branch_id"`
		PackageID    *uuid.UUID `json:"package_id"`
		Kind         string     `json:"kind"`
		EventAt      time.Time  `json:"event_at"`
		Pax          int        `json:"pax"`
		ContactName  string     `json:"contact_name"`
		ContactPhone string     `json:"contact_phone"`
		Notes        string     `json:"notes"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Kind != "catering" && in.Kind != "private_dining" && in.Kind != "event" {
		return nil, httpx.BadRequest("kind must be catering, private_dining or event")
	}
	if strings.TrimSpace(in.ContactName) == "" || strings.TrimSpace(in.ContactPhone) == "" || in.Pax < 1 || in.Pax > 2000 || len(in.Notes) > 2000 {
		return nil, httpx.BadRequest("contact name, phone and guest count are required")
	}
	if in.EventAt.Before(time.Now().Add(24 * time.Hour)) {
		return nil, httpx.BadRequest("events need at least 24 hours notice")
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT b.merchant_id FROM branches b JOIN merchants mc ON mc.id=b.merchant_id JOIN merchant_profiles p ON p.merchant_id=mc.id WHERE b.id=$1 AND b.active AND mc.status='active' AND p.listed AND merchant_has_module(mc.id,'catering')`, in.BranchID).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("restaurant")
	}
	var out Req
	err := m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		var quote *int64
		if in.PackageID != nil {
			var per int64
			var minP, maxP, lead int
			if err := tx.QueryRow(r.Context(), `SELECT price_per_head_cents,min_pax,max_pax,lead_days FROM catering_packages WHERE id=$1 AND active`, *in.PackageID).Scan(&per, &minP, &maxP, &lead); err != nil {
				return httpx.NotFound("package")
			}
			if in.Pax < minP || in.Pax > maxP {
				return httpx.BadRequest("this package serves between its minimum and maximum guest numbers")
			}
			if in.EventAt.Before(time.Now().AddDate(0, 0, lead)) {
				return httpx.Conflict("lead_time", "this package needs more notice")
			}
			q := per * int64(in.Pax)
			quote = &q // package pricing is fixed, so the quote is automatic
		}
		rows, err := tx.Query(r.Context(), `INSERT INTO catering_requests(merchant_id,branch_id,customer_id,package_id,kind,event_at,pax,contact_name,contact_phone,notes,quote_cents,status)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,CASE WHEN $11::bigint IS NULL THEN 'requested' ELSE 'quoted' END) RETURNING `+reqCols,
			merchant, in.BranchID, id.CustomerID, in.PackageID, in.Kind, in.EventAt, in.Pax, in.ContactName, in.ContactPhone, in.Notes, quote)
		if err != nil {
			return err
		}
		defer rows.Close()
		if rows.Next() {
			out, err = scanReq(rows)
			return err
		}
		return rows.Err()
	})
	return out, err
}

func (m *Module) myRequests(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT c.id,c.kind,c.package_id,c.event_at,c.pax,c.contact_name,c.contact_phone,c.notes,c.quote_cents,c.deposit_cents,c.deposit_status,c.status,mc.name FROM catering_requests c JOIN merchants mc ON mc.id=c.merchant_id WHERE c.customer_id=$1 ORDER BY c.event_at DESC`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Req, error) {
		var x Req
		err := rs.Scan(&x.ID, &x.Kind, &x.PackageID, &x.EventAt, &x.Pax, &x.ContactName, &x.ContactPhone, &x.Notes, &x.QuoteCents, &x.DepositCents, &x.DepositState, &x.Status, &x.Restaurant)
		return x, err
	})
}

func (m *Module) listRequests(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT `+reqCols+` FROM catering_requests ORDER BY event_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, scanReq)
}

func (m *Module) quote(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		QuoteCents   int64 `json:"quote_cents"`
		DepositCents int64 `json:"deposit_cents"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.QuoteCents <= 0 || in.DepositCents < 0 || in.DepositCents > in.QuoteCents {
		return nil, httpx.BadRequest("quote must be positive and the deposit cannot exceed it")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE catering_requests SET quote_cents=$2,deposit_cents=$3,status='quoted' WHERE id=$1 AND status IN ('requested','quoted')`, rid, in.QuoteCents, in.DepositCents)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.Conflict("not_quotable", "this request can no longer be quoted")
	}
	return map[string]any{"ok": true}, nil
}

func (m *Module) decline(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, m.endRequest(r, tx, id.MerchantID, rid, "declined", false, id)
}

func (m *Module) complete(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	tag, err := tx.Exec(r.Context(), `UPDATE catering_requests SET status='completed' WHERE id=$1 AND status='accepted' AND event_at<now()+interval '1 day'`, rid)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.Conflict("not_completable", "only accepted events can be completed, on or after the event day")
	}
	return map[string]any{"ok": true}, nil
}

// accept: the customer pays the deposit through the gateway; the request becomes 'accepted'.
func (m *Module) accept(r *http.Request, ptx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Method    string `json:"method"`
		Reference string `json:"reference"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT merchant_id FROM catering_requests WHERE id=$1 AND customer_id=$2`, rid, id.CustomerID).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("request")
	}
	var out map[string]any
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		var status string
		var quote *int64
		var dep int64
		var evAt time.Time
		if err := tx.QueryRow(r.Context(), `SELECT status,quote_cents,deposit_cents,event_at FROM catering_requests WHERE id=$1 FOR UPDATE`, rid).Scan(&status, &quote, &dep, &evAt); err != nil {
			return httpx.NotFound("request")
		}
		if status == "accepted" {
			out = map[string]any{"ok": true, "replayed": true}
			return nil
		}
		if status != "quoted" || quote == nil {
			return httpx.Conflict("not_quoted", "this request has no active quote")
		}
		if evAt.Before(time.Now().Add(24 * time.Hour)) {
			return httpx.Conflict("too_late", "the event is too close to accept")
		}
		state, ref := "none", ""
		if dep > 0 {
			var err error
			ref, err = m.Payments.Providers.ChargeOnline(r.Context(), in.Method, dep, "catering-"+rid.String(), in.Reference)
			if err != nil {
				return err
			}
			state = "held"
			if err := payment.BookLedger(r.Context(), tx, merchant, "catering_deposit", in.Method, dep, "catering "+rid.String()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(r.Context(), `UPDATE catering_requests SET status='accepted',deposit_status=$2,deposit_ref=$3 WHERE id=$1`, rid, state, in.Method+":"+ref); err != nil {
			return err
		}
		out = map[string]any{"ok": true, "deposit_cents": dep}
		return nil
	})
	return out, err
}

func (m *Module) cancelReq(r *http.Request, ptx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT merchant_id FROM catering_requests WHERE id=$1 AND customer_id=$2`, rid, id.CustomerID).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("request")
	}
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		return m.endRequest(r, tx, merchant, rid, "cancelled", true, nil)
	})
	return map[string]any{"ok": true}, err
}

// endRequest closes a request and settles the deposit: restaurant-initiated ends always refund; customer cancellations
// refund only when at least 7 days before the event.
func (m *Module) endRequest(r *http.Request, tx pgx.Tx, merchant, rid uuid.UUID, to string, byCustomer bool, actor *httpx.Identity) error {
	var status, depState, depRef string
	var dep int64
	var evAt time.Time
	if err := tx.QueryRow(r.Context(), `SELECT status,deposit_status,deposit_ref,deposit_cents,event_at FROM catering_requests WHERE id=$1 FOR UPDATE`, rid).Scan(&status, &depState, &depRef, &dep, &evAt); err != nil {
		return httpx.NotFound("request")
	}
	if status == to {
		return nil
	}
	if status == "completed" || status == "cancelled" || status == "declined" {
		return httpx.Conflict("closed", "this request is already closed")
	}
	newDep := depState
	if depState == "held" {
		if !byCustomer || time.Until(evAt) >= 7*24*time.Hour {
			parts := strings.SplitN(depRef, ":", 2)
			ref := ""
			if len(parts) == 2 {
				ref = parts[1]
			}
			if _, err := m.Payments.Providers.RefundOnline(r.Context(), parts[0], rid.String(), uuid.NewString(), ref, dep); err != nil {
				return httpx.Err(502, "provider_unavailable", "could not refund the deposit right now; try again shortly")
			}
			if err := payment.BookLedger(r.Context(), tx, merchant, "catering_refund", parts[0], -dep, "catering "+rid.String()); err != nil {
				return err
			}
			newDep = "refunded"
		} else {
			newDep = "forfeited"
		}
	}
	if _, err := tx.Exec(r.Context(), `UPDATE catering_requests SET status=$2,deposit_status=$3 WHERE id=$1`, rid, to, newDep); err != nil {
		return err
	}
	if actor != nil {
		return audit.Log(r.Context(), tx, actor, merchant, audit.Entry{Action: "catering." + to, EntityType: "catering_request", EntityID: rid.String(), Meta: map[string]any{"deposit": newDep}})
	}
	return nil
}
