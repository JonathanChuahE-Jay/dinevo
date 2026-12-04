// Package web holds small route helpers so feature modules stay short and every
// route states its auth requirement explicitly.
package web

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

// Rt registers handlers on a chi router with explicit auth modes.
type Rt struct {
	R chi.Router
	D *db.DB
	// Module, when set, gates every Tenant route on the merchant's plan/add-on entitlements.
	Module string
}

// With returns a copy whose Tenant routes require the given module.
func (rt Rt) With(module string) Rt { rt.Module = module; return rt }

type TxFn func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error)

// Tenant: staff identity with perm (empty = any tenant user), runs in an RLS-scoped tx.
func (rt Rt) Tenant(method, path, perm string, status int, fn TxFn) {
	rt.R.Method(method, path, httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		var id *httpx.Identity
		var err error
		if perm == "" {
			id, err = httpx.RequireTenant(r)
		} else {
			id, err = httpx.RequireTenant(r, perm)
		}
		if err != nil {
			return err
		}
		var out any
		if err := rt.D.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) (e error) {
			if rt.Module != "" {
				var ok bool
				if err := tx.QueryRow(r.Context(), `SELECT merchant_has_module($1,$2)`, id.MerchantID, rt.Module).Scan(&ok); err != nil {
					return err
				}
				if !ok {
					return httpx.Err(402, "module_not_included", "your plan does not include this feature").With("module", rt.Module)
				}
			}
			out, e = fn(r, tx, id)
			return
		}); err != nil {
			return err
		}
		return write(w, status, out)
	}))
}

// Admin: platform admin, platform (RLS-bypassing) tx.
func (rt Rt) Admin(method, path string, status int, fn TxFn) {
	rt.R.Method(method, path, httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		id, err := httpx.Require(r)
		if err != nil {
			return err
		}
		if !id.PlatformAdmin {
			return httpx.Forbidden("platform admin only")
		}
		var out any
		if err := rt.D.PlatformTx(r.Context(), func(tx pgx.Tx) (e error) { out, e = fn(r, tx, id); return }); err != nil {
			return err
		}
		return write(w, status, out)
	}))
}

// Customer: authenticated end customer; platform tx (handlers must filter by id.CustomerID).
func (rt Rt) Customer(method, path string, status int, fn TxFn) {
	rt.R.Method(method, path, httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		id := httpx.IdentityFrom(r.Context())
		if id == nil || id.CustomerID == uuid.Nil {
			return httpx.Unauthorized("customer login required")
		}
		var out any
		if err := rt.D.PlatformTx(r.Context(), func(tx pgx.Tx) (e error) { out, e = fn(r, tx, id); return }); err != nil {
			return err
		}
		return write(w, status, out)
	}))
}

// Public: no auth; platform tx. Handlers must validate any capability token themselves.
func (rt Rt) Public(method, path string, status int, fn func(r *http.Request, tx pgx.Tx) (any, error)) {
	rt.R.Method(method, path, httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		var out any
		if err := rt.D.PlatformTx(r.Context(), func(tx pgx.Tx) (e error) { out, e = fn(r, tx); return }); err != nil {
			return err
		}
		return write(w, status, out)
	}))
}

// write sends JSON, or raw bytes/strings via Raw.
func write(w http.ResponseWriter, status int, out any) error {
	if raw, ok := out.(Raw); ok {
		if raw.ContentType != "" {
			w.Header().Set("Content-Type", raw.ContentType)
		}
		w.WriteHeader(status)
		_, err := w.Write(raw.Body)
		return err
	}
	httpx.JSON(w, status, out)
	return nil
}

// Raw is a non-JSON response.
type Raw struct {
	ContentType string
	Body        []byte
}

func ID(r *http.Request, name string) (uuid.UUID, error) {
	return httpx.ParseUUID(chi.URLParam(r, name), name)
}
func Param(r *http.Request, name string) string { return chi.URLParam(r, name) }

// Decode is httpx.Decode.
func Decode(r *http.Request, v any) error { return httpx.Decode(r, v) }

// Scan helpers.
func Collect[T any](rows pgx.Rows, scan func(pgx.Rows) (T, error)) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
