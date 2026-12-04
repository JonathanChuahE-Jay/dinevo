-- +goose Up
-- Phase 2 foundation: end customers (global identity), QR table tokens, consent.

CREATE TABLE customers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email text,
  phone text,
  name text NOT NULL DEFAULT '',
  password_hash text,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled','deleted')),
  locale text NOT NULL DEFAULT 'en',
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (status = 'deleted' OR email IS NOT NULL OR phone IS NOT NULL)
);
CREATE UNIQUE INDEX customers_email_uq ON customers (lower(email)) WHERE email IS NOT NULL AND status <> 'deleted';
CREATE UNIQUE INDEX customers_phone_uq ON customers (phone) WHERE phone IS NOT NULL AND status <> 'deleted';

CREATE TABLE customer_refresh_tokens (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  customer_id uuid NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
  family_id uuid NOT NULL,
  token_hash text NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  used_at timestamptz,
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

-- Global tables are never readable by the tenant role.
REVOKE ALL ON customers, customer_refresh_tokens FROM restaurant_app;

-- Unguessable per-table token printed in the QR code. Resolved only by the platform role.
ALTER TABLE dining_tables ADD COLUMN qr_token text NOT NULL DEFAULT substr(replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''), 1, 24);
CREATE UNIQUE INDEX dining_tables_qr_token_uq ON dining_tables(qr_token);

-- Order provenance + customer link (nullable: walk-in POS orders have none).
ALTER TABLE orders ADD COLUMN customer_id uuid REFERENCES customers(id);
ALTER TABLE orders ADD COLUMN source text NOT NULL DEFAULT 'pos' CHECK (source IN ('pos','qr','app','web'));
CREATE INDEX orders_customer ON orders(customer_id) WHERE customer_id IS NOT NULL;

-- +goose Down
ALTER TABLE orders DROP COLUMN source, DROP COLUMN customer_id;
ALTER TABLE dining_tables DROP COLUMN qr_token;
DROP TABLE customer_refresh_tokens, customers;
