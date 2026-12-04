// Package config loads runtime configuration from the environment.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env           string
	Addr          string
	OwnerURL      string // migrations / bootstrap (table owner)
	AppURL        string // restaurant_app: RLS enforced
	PlatformURL   string // restaurant_platform: BYPASSRLS (identity + super admin only)
	AppPassword   string
	PlatformPass  string
	JWTSecret     string
	AccessTTL     time.Duration
	RefreshTTL    time.Duration
	AutoApprove   bool
	CORSOrigins   []string
	RunMigrations bool
}

func Load() (Config, error) {
	c := Config{
		Env:           get("APP_ENV", "development"),
		Addr:          get("ADDR", ":8080"),
		OwnerURL:      get("DATABASE_URL", "postgres://postgres:postgres@localhost:5432/restaurant_os?sslmode=disable"),
		AppPassword:   get("APP_DB_PASSWORD", "restaurant_app_dev"),
		PlatformPass:  get("PLATFORM_DB_PASSWORD", "restaurant_platform_dev"),
		JWTSecret:     get("JWT_SECRET", ""),
		AccessTTL:     dur("ACCESS_TTL", 15*time.Minute),
		RefreshTTL:    dur("REFRESH_TTL", 30*24*time.Hour),
		AutoApprove:   get("AUTO_APPROVE_MERCHANTS", "false") == "true",
		RunMigrations: get("RUN_MIGRATIONS", "true") == "true",
		CORSOrigins:   splitCSV(get("CORS_ORIGINS", "http://localhost:5171,http://localhost:5172,http://localhost:5173,http://localhost:5174")),
	}
	var err error
	if c.AppURL = os.Getenv("APP_DATABASE_URL"); c.AppURL == "" {
		if c.AppURL, err = WithUser(c.OwnerURL, "restaurant_app", c.AppPassword); err != nil {
			return c, err
		}
	}
	if c.PlatformURL = os.Getenv("PLATFORM_DATABASE_URL"); c.PlatformURL == "" {
		if c.PlatformURL, err = WithUser(c.OwnerURL, "restaurant_platform", c.PlatformPass); err != nil {
			return c, err
		}
	}
	if c.JWTSecret == "" {
		if c.Env == "production" {
			return c, fmt.Errorf("JWT_SECRET is required in production")
		}
		c.JWTSecret = "dev-only-secret-change-me-dev-only-secret"
	}
	if len(c.JWTSecret) < 32 {
		return c, fmt.Errorf("JWT_SECRET must be at least 32 characters")
	}
	return c, nil
}

// WithUser swaps the credentials in a postgres URL.
func WithUser(raw, user, pass string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	u.User = url.UserPassword(user, pass)
	return u.String(), nil
}

func get(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func dur(k string, d time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if p, err := time.ParseDuration(v); err == nil {
			return p
		}
		if n, err := strconv.Atoi(v); err == nil {
			return time.Duration(n) * time.Second
		}
	}
	return d
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
