// Package migrate bootstraps database roles and applies goose migrations.
package migrate

import (
	"context"
	"database/sql"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed all:sql
var files embed.FS

// Bootstrap creates the two application roles. Needs a role allowed to CREATE ROLE
// ... BYPASSRLS (superuser). On managed databases create these roles by hand and
// set RUN_MIGRATIONS/APP_DATABASE_URL/PLATFORM_DATABASE_URL accordingly.
func Bootstrap(ctx context.Context, ownerURL, appPass, platformPass string) error {
	conn, err := pgx.Connect(ctx, ownerURL)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var dbName string
	if err := conn.QueryRow(ctx, `SELECT current_database()`).Scan(&dbName); err != nil {
		return err
	}
	stmts := []string{
		`DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='restaurant_app') THEN CREATE ROLE restaurant_app LOGIN NOBYPASSRLS; END IF; END $$`,
		`DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='restaurant_platform') THEN CREATE ROLE restaurant_platform LOGIN BYPASSRLS; END IF; END $$`,
		fmt.Sprintf(`ALTER ROLE restaurant_app PASSWORD %s`, quote(appPass)),
		fmt.Sprintf(`ALTER ROLE restaurant_platform PASSWORD %s`, quote(platformPass)),
		fmt.Sprintf(`GRANT CONNECT ON DATABASE %s TO restaurant_app, restaurant_platform`, pgx.Identifier{dbName}.Sanitize()),
	}
	for _, s := range stmts {
		if _, err := conn.Exec(ctx, s); err != nil {
			return fmt.Errorf("bootstrap: %w", err)
		}
	}
	return nil
}

func quote(s string) string {
	out := "'"
	for _, r := range s {
		if r == '\'' {
			out += "''"
		} else {
			out += string(r)
		}
	}
	return out + "'"
}

// Up applies all pending migrations as the owner role.
func Up(ctx context.Context, ownerURL string) error {
	sqlDB, err := sql.Open("pgx", ownerURL)
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	goose.SetBaseFS(files)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.UpContext(ctx, sqlDB, "sql")
}
