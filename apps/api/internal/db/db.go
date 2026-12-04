// Package db wraps the two connection pools and enforces tenant context.
//
// Tenant work MUST go through DB.Tenant, which opens a transaction and sets
// app.merchant_id so Postgres Row-Level Security filters every query.
// Platform work (identity, super admin, onboarding) uses DB.Platform, a role
// that bypasses RLS, and must filter by merchant explicitly.
package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dinevo/restaurant-os/api/internal/clock"
)

type DB struct {
	App      *pgxpool.Pool
	Platform *pgxpool.Pool
}

// newPool opens a pool whose sessions use the platform business timezone, so current_date and
// date casts mean the same thing regardless of the database server's own TimeZone setting.
func newPool(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.RuntimeParams["timezone"] = clock.Name()
	return pgxpool.NewWithConfig(ctx, cfg)
}

func Open(ctx context.Context, appURL, platformURL string) (*DB, error) {
	app, err := newPool(ctx, appURL)
	if err != nil {
		return nil, fmt.Errorf("app pool: %w", err)
	}
	plat, err := newPool(ctx, platformURL)
	if err != nil {
		app.Close()
		return nil, fmt.Errorf("platform pool: %w", err)
	}
	if err := app.Ping(ctx); err != nil {
		return nil, fmt.Errorf("app ping: %w", err)
	}
	if err := plat.Ping(ctx); err != nil {
		return nil, fmt.Errorf("platform ping: %w", err)
	}
	return &DB{App: app, Platform: plat}, nil
}

func (d *DB) Close() {
	d.App.Close()
	d.Platform.Close()
}

// Tenant runs fn in a transaction scoped to one merchant. Serialization
// failures and deadlocks are retried a few times.
func (d *DB) Tenant(ctx context.Context, merchantID uuid.UUID, fn func(tx pgx.Tx) error) error {
	if merchantID == uuid.Nil {
		return errors.New("db: tenant transaction without merchant id")
	}
	return run(ctx, d.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.merchant_id', $1, true)`, merchantID.String()); err != nil {
			return err
		}
		return fn(tx)
	})
}

// PlatformTx runs fn in a transaction on the RLS-bypassing pool.
func (d *DB) PlatformTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return run(ctx, d.Platform, fn)
}

func run(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		err = runOnce(ctx, pool, fn)
		if err == nil || !Retryable(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 15 * time.Millisecond):
		}
	}
	return err
}

func runOnce(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}

// Retryable reports serialization failures and deadlocks.
func Retryable(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && (pe.Code == "40001" || pe.Code == "40P01")
}

// IsUnique reports a unique violation (optionally for a named constraint/index).
func IsUnique(err error, constraint ...string) bool {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "23505" {
		return false
	}
	if len(constraint) == 0 {
		return true
	}
	for _, c := range constraint {
		if pe.ConstraintName == c {
			return true
		}
	}
	return false
}

func IsFK(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23503"
}

func IsCheck(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23514"
}
