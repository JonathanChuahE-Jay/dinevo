package platform

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// APIRoutes mounts the read-only merchant API (/api/*) authenticated by API key.
func (m *Module) APIRoutes(r chi.Router, list func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error), menu func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error)) {
	r.Route("/api", func(r chi.Router) {
		r.Use(m.keyAuth)
		rt := web.Rt{R: r, D: m.DB}
		rt.Tenant("GET", "/orders", "order.view", 200, func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			if !hasScope(r, "orders:read") {
				return nil, httpx.Forbidden("api key lacks scope orders:read")
			}
			return list(r, tx, id)
		})
		rt.Tenant("GET", "/menu", "menu.view", 200, func(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			if !hasScope(r, "menu:read") {
				return nil, httpx.Forbidden("api key lacks scope menu:read")
			}
			return menu(r, tx, id)
		})
	})
}

type scopeKey struct{}

func hasScope(r *http.Request, want string) bool {
	sc, _ := r.Context().Value(scopeKey{}).([]string)
	for _, s := range sc {
		if s == "read" || s == want {
			return true
		}
	}
	return false
}

func (m *Module) keyAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !strings.HasPrefix(tok, "ros_") {
			httpx.WriteError(w, r, httpx.Unauthorized("api key required"))
			return
		}
		id, scopes, err := m.AuthenticateKey(r.Context(), tok)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		ctx := httpx.WithIdentity(r.Context(), id)
		ctx = contextWith(ctx, scopes)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
