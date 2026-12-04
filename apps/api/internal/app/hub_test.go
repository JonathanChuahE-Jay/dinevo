package app_test

import (
	"github.com/dinevo/restaurant-os/api/internal/app"
	"github.com/dinevo/restaurant-os/api/internal/config"
	"github.com/dinevo/restaurant-os/api/internal/kds"
	"net/http/httptest"
	"time"
)

// newHub rebuilds the app so the test can run the hub that the test server's handler uses.
func newHub(e *env) *kds.Hub {
	cfg := config.Config{JWTSecret: "test-secret-test-secret-test-secret-123", AccessTTL: time.Hour, RefreshTTL: 24 * time.Hour, AutoApprove: true}
	a := app.New(cfg, e.tu.DB, true)
	e.srv.Close()
	e.srv = httptest.NewServer(a.Handler)
	return a.Hub
}
