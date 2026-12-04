package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/dinevo/restaurant-os/api/internal/app"
	"github.com/dinevo/restaurant-os/api/internal/config"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/migrate"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.RunMigrations {
		if err := migrate.Bootstrap(ctx, cfg.OwnerURL, cfg.AppPassword, cfg.PlatformPass); err != nil {
			slog.Error("bootstrap roles", "err", err)
			os.Exit(1)
		}
		if err := migrate.Up(ctx, cfg.OwnerURL); err != nil {
			slog.Error("migrate", "err", err)
			os.Exit(1)
		}
	}
	d, err := db.Open(ctx, cfg.AppURL, cfg.PlatformURL)
	if err != nil {
		slog.Error("database", "err", err)
		os.Exit(1)
	}
	defer d.Close()

	a := app.New(cfg, d, cfg.Env != "production")
	go a.Hub.Run(ctx)
	go a.Notify.Run(ctx)
	go a.Platform.Run(ctx)
	go runBilling(ctx, a)
	go runDaily(ctx, a)

	srv := &http.Server{Addr: cfg.Addr, Handler: a.Handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		slog.Info("listening", "addr", cfg.Addr, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server", "err", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

// runBilling issues the current month's invoices (idempotent) once an hour; the unique
// (merchant, month) key makes repeated runs and multiple instances harmless.
func runBilling(ctx context.Context, a *app.App) {
	tax := 800
	if v, err := strconv.Atoi(os.Getenv("BILLING_TAX_BPS")); err == nil {
		tax = v
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := a.Billing.RunBilling(ctx, time.Now(), tax); err != nil {
			slog.Error("billing run", "err", err)
		} else if n > 0 {
			slog.Info("invoices created", "n", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// runDaily runs the periodic money-moving jobs. Each is idempotent and safe across multiple instances
// (row locks / unique keys), so a restart or a second replica cannot double-charge or double-refund.
func runDaily(ctx context.Context, a *app.App) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if r, f, err := a.Stored.RenewDue(ctx); err != nil {
			slog.Error("subscription renewals", "err", err)
		} else if r+f > 0 {
			slog.Info("subscription renewals", "renewed", r, "failed", f)
		}
		if n, err := a.Market.ExpireClaims(ctx); err != nil {
			slog.Error("surplus expiry", "err", err)
		} else if n > 0 {
			slog.Info("surplus claims expired and refunded", "n", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
