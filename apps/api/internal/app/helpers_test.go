package app_test

import (
	"github.com/jackc/pgx/v5"
	"io"
	"net/http"
	"time"

	"github.com/dinevo/restaurant-os/api/internal/app"
	"github.com/dinevo/restaurant-os/api/internal/config"
)

// newApp builds a second App instance on the same database (for running workers directly).
func newApp(e *env) *app.App {
	cfg := config.Config{JWTSecret: "test-secret-test-secret-test-secret-123", AccessTTL: time.Hour, RefreshTTL: 24 * time.Hour, AutoApprove: true}
	return app.New(cfg, e.tu.DB, true)
}

// doHost performs a request with a custom Host header (custom-domain routing).
func doHost(c *client, path, host string) resp {
	req, _ := http.NewRequest("GET", c.e.srv.URL+path, nil)
	req.Host = host
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return resp{Status: res.StatusCode, Raw: raw}
}

type pgxTx = pgx.Tx
