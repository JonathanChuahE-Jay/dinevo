-- +goose Up
-- Roles restaurant_app (RLS enforced) and restaurant_platform (BYPASSRLS) are created by migrate.Bootstrap.
GRANT USAGE ON SCHEMA public TO restaurant_app, restaurant_platform;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO restaurant_platform;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO restaurant_app, restaurant_platform;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO restaurant_app;

-- Global tables: the tenant role must never read other tenants' users or tokens.
-- Identity operations run on the platform pool and always filter by merchant_id explicitly.
REVOKE ALL ON users, refresh_tokens FROM restaurant_app;
REVOKE ALL ON plans FROM restaurant_app;
GRANT SELECT ON plans TO restaurant_app;

-- Append-only tables: no UPDATE/DELETE even before the trigger fires.
REVOKE UPDATE, DELETE ON audit_log, order_events, ledger_entries, stock_movements FROM restaurant_app, restaurant_platform;

-- Future tables created by the migration role get the same defaults.
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO restaurant_app, restaurant_platform;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO restaurant_app, restaurant_platform;

-- +goose Down
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM restaurant_app, restaurant_platform;
