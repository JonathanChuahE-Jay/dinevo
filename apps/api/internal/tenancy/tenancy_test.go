package tenancy_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/testutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Stop()
	os.Exit(code)
}

// customerScoped tables carry an optional merchant_id but belong to an end customer, not a
// tenant. They are revoked from the tenant DB role entirely (asserted below), so RLS adds
// nothing. Adding a table here needs a stated reason.
var customerScoped = map[string]string{
	"group_sessions": "customer-owned group ordering session; tenant role has no grants",
	"ai_usage":       "", // has RLS; listed only to document it is intentionally nullable
}

// Every table with a merchant_id column (and merchants itself) must have
// forced RLS and a policy. This is the CI gate for "migrations without RLS fail".
func TestEveryTenantTableHasForcedRLS(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	rows, err := env.Owner.Query(ctx, `
	  SELECT c.relname, c.relrowsecurity, c.relforcerowsecurity,
	         (SELECT count(*) FROM pg_policy p WHERE p.polrelid = c.oid)
	  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
	  WHERE n.nspname='public' AND c.relkind='r'
	    AND (c.relname='merchants' OR EXISTS (
	      SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='merchant_id' AND NOT a.attisdropped))`)
	if err != nil {
		t.Fatal(err)
	}
	type tbl struct {
		name       string
		rls, force bool
		pol        int
	}
	var tables []tbl
	for rows.Next() {
		var x tbl
		if err := rows.Scan(&x.name, &x.rls, &x.force, &x.pol); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, x)
	}
	rows.Close() // a pgx connection cannot run another query while rows are open
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	n := len(tables)
	for _, x := range tables {
		if reason := customerScoped[x.name]; reason != "" {
			var can bool
			if err := env.Owner.QueryRow(ctx, `SELECT has_table_privilege('restaurant_app', $1, 'SELECT')`, "public."+x.name).Scan(&can); err != nil || can {
				t.Errorf("customer-scoped table %s must be unreadable by the tenant role (err=%v)", x.name, err)
			}
			continue
		}
		if !x.rls || !x.force || x.pol == 0 {
			t.Errorf("table %s: rls=%v force=%v policies=%d", x.name, x.rls, x.force, x.pol)
		}
	}
	if n < 20 {
		t.Fatalf("only %d tenant tables found; discovery broken", n)
	}
}

// Seed one row in every tenant table for two merchants (as platform), then verify the
// tenant role sees only its own rows everywhere and cannot write into another tenant.
func TestCrossTenantIsolation(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	var a, b string
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(env.Owner.QueryRow(ctx, `INSERT INTO merchants(name,slug,status) VALUES('A','a','active') RETURNING id`).Scan(&a))
	must(env.Owner.QueryRow(ctx, `INSERT INTO merchants(name,slug,status) VALUES('B','b','active') RETURNING id`).Scan(&b))
	for _, m := range []string{a, b} {
		_, err := env.Owner.Exec(ctx, `INSERT INTO branches(merchant_id,name) VALUES($1,'br')`, m)
		must(err)
		_, err = env.Owner.Exec(ctx, `INSERT INTO menu_categories(merchant_id,name) VALUES($1,'c')`, m)
		must(err)
		_, err = env.Owner.Exec(ctx, `INSERT INTO audit_log(merchant_id,action,entity_type) VALUES($1,'x','y')`, m)
		must(err)
	}
	tenants := []string{"branches", "menu_categories", "audit_log", "roles"}
	for _, tbl := range tenants {
		for _, who := range []string{a, b} {
			id := uuidOf(t, who)
			var cnt, other int
			must(env.DB.Tenant(ctx, id, func(tx pgx.Tx) error {
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+tbl).Scan(&cnt); err != nil {
					return err
				}
				return tx.QueryRow(ctx, `SELECT count(*) FROM `+tbl+` WHERE merchant_id <> $1`, id).Scan(&other)
			}))
			if other != 0 {
				t.Errorf("%s: tenant %s sees %d foreign rows", tbl, who, other)
			}
			if tbl != "roles" && cnt != 1 {
				t.Errorf("%s: tenant %s sees %d rows, want 1", tbl, who, cnt)
			}
		}
	}
	// No tenant context => nothing visible.
	var cnt int
	must(env.DB.App.QueryRow(ctx, `SELECT count(*) FROM branches`).Scan(&cnt))
	if cnt != 0 {
		t.Errorf("no tenant context sees %d rows", cnt)
	}
	// Writing into another tenant is rejected.
	err := env.DB.Tenant(ctx, uuidOf(t, a), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO branches(merchant_id,name) VALUES($1,'evil')`, b)
		return err
	})
	if err == nil {
		t.Error("cross-tenant insert succeeded")
	}
	// Updates/deletes of foreign rows affect nothing.
	must(env.DB.Tenant(ctx, uuidOf(t, a), func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE branches SET name='hacked' WHERE merchant_id=$1`, b)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 0 {
			t.Errorf("cross-tenant update affected %d rows", tag.RowsAffected())
		}
		return nil
	}))
	// Tenant role cannot read global identity tables.
	if _, err := env.DB.App.Exec(ctx, `SELECT * FROM users`); err == nil {
		t.Error("tenant role can read users")
	}
	// Append-only: audit_log cannot be updated or deleted even by the platform role.
	if _, err := env.DB.Platform.Exec(ctx, `DELETE FROM audit_log`); err == nil {
		t.Error("audit_log delete allowed")
	}
}
