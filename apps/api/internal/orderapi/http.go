// Package orderapi exposes order and payment HTTP routes.
package orderapi

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/payment"
)

// Module wires order + payment HTTP routes.
type Module struct {
	Orders   *order.Service
	Payments *payment.Service
}

func (m *Module) Routes(r chi.Router) {
	h := func(f func(http.ResponseWriter, *http.Request) error) http.Handler { return httpx.Handler(f) }
	r.Method("GET", "/branches/{id}/orders", h(m.list))
	r.Method("POST", "/orders", h(m.create))
	r.Method("GET", "/orders/{id}", h(m.get))
	r.Method("POST", "/orders/{id}/lines", h(m.addLines))
	r.Method("POST", "/orders/{id}/place", h(m.place))
	r.Method("POST", "/orders/{id}/status", h(m.status))
	r.Method("POST", "/orders/{id}/discount", h(m.discount))
	r.Method("POST", "/orders/{id}/payments", h(m.pay))
	r.Method("POST", "/orders/{id}/lines/{lineId}/status", h(m.lineStatus))
	r.Method("POST", "/orders/{id}/lines/{lineId}/cancel", h(m.lineCancel))
	r.Method("POST", "/payments/{id}/refunds", h(m.refund))
}

func (m *Module) run(w http.ResponseWriter, r *http.Request, status int, perm string, f func(tx pgx.Tx, id *httpx.Identity) (any, error)) error {
	id, err := httpx.RequireTenant(r, perm)
	if err != nil {
		return err
	}
	var out any
	err = m.Orders.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) (e error) {
		out, e = f(tx, id)
		return
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, status, out)
	return nil
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) error {
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermOrderView, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		if err := checkBranch(id, bid); err != nil {
			return nil, err
		}
		q := r.URL.Query()
		var st []string
		if s := q.Get("status"); s != "" {
			st = strings.Split(s, ",")
		}
		os, err := m.Orders.List(r.Context(), tx, order.ListFilter{BranchID: bid, Statuses: st, Active: q.Get("active") == "true", Day: q.Get("day")})
		if err != nil {
			return nil, err
		}
		if os == nil {
			os = []*order.Order{}
		}
		return os, nil
	})
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) error {
	var in order.CreateInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	return m.run(w, r, 201, auth.PermOrderCreate, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		o, _, err := m.Orders.Create(r.Context(), tx, id, in, order.Opts{})
		return o, err
	})
}

type detail struct {
	*order.Order
	Payments []payment.Payment `json:"payments"`
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) error {
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermOrderView, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		o, err := m.Orders.Get(r.Context(), tx, oid, false)
		if err != nil {
			return nil, err
		}
		if err := checkBranch(id, o.BranchID); err != nil {
			return nil, err
		}
		ps, err := m.Payments.ListForOrder(r.Context(), tx, oid)
		return detail{o, ps}, err
	})
}

func (m *Module) addLines(w http.ResponseWriter, r *http.Request) error {
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	var in struct {
		Lines []order.LineInput `json:"lines"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermOrderCreate, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		return m.Orders.AddLines(r.Context(), tx, id, oid, in.Lines, order.Opts{})
	})
}

func (m *Module) place(w http.ResponseWriter, r *http.Request) error {
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermOrderCreate, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		return m.Orders.Place(r.Context(), tx, id, oid)
	})
}

func (m *Module) status(w http.ResponseWriter, r *http.Request) error {
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	var in struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermOrderView, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		return m.Orders.Transition(r.Context(), tx, id, oid, in.Status, in.Reason)
	})
}

func (m *Module) discount(w http.ResponseWriter, r *http.Request) error {
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	var in struct {
		PercentBps int    `json:"percent_bps"`
		FixedCents int64  `json:"fixed_cents"`
		Note       string `json:"note"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermDiscount, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		return m.Orders.SetDiscount(r.Context(), tx, id, oid, in.PercentBps, in.FixedCents, in.Note)
	})
}

func (m *Module) pay(w http.ResponseWriter, r *http.Request) error {
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	var in payment.TakeInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	// A declined card must persist the failed attempt, so failures are returned
	// as data (status "failed") rather than errors; the transaction still commits.
	return m.run(w, r, 200, auth.PermPaymentTake, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		p, o, err := m.Payments.Take(r.Context(), tx, id, oid, in, false)
		if err != nil {
			return nil, err
		}
		return map[string]any{"payment": p, "order": o}, nil
	})
}

func (m *Module) refund(w http.ResponseWriter, r *http.Request) error {
	pid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "payment id")
	if err != nil {
		return err
	}
	var in payment.RefundInput
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermPaymentRefund, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		rf, o, err := m.Payments.RefundPayment(r.Context(), tx, id, pid, in)
		if err != nil {
			return nil, err
		}
		return map[string]any{"refund": rf, "order": o}, nil
	})
}

func (m *Module) lineStatus(w http.ResponseWriter, r *http.Request) error {
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	lid, err := httpx.ParseUUID(chi.URLParam(r, "lineId"), "line id")
	if err != nil {
		return err
	}
	var in struct {
		Status string `json:"status"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermOrderView, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		return m.Orders.SetLineStatus(r.Context(), tx, id, oid, lid, in.Status)
	})
}

func (m *Module) lineCancel(w http.ResponseWriter, r *http.Request) error {
	oid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "order id")
	if err != nil {
		return err
	}
	lid, err := httpx.ParseUUID(chi.URLParam(r, "lineId"), "line id")
	if err != nil {
		return err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	return m.run(w, r, 200, auth.PermOrderView, func(tx pgx.Tx, id *httpx.Identity) (any, error) {
		return m.Orders.CancelLine(r.Context(), tx, id, oid, lid, in.Reason)
	})
}

func checkBranch(id *httpx.Identity, b uuid.UUID) error {
	if !id.CanBranch(b) {
		return httpx.Forbidden("no access to this branch")
	}
	return nil
}
