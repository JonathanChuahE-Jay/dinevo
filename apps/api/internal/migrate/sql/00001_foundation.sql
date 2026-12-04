-- +goose Up
-- Foundation: tenancy, identity, audit, outbox, idempotency.
-- Conventions
--   * money is bigint minor units (sen), rates are basis points
--   * every tenant table has merchant_id + FORCE ROW LEVEL SECURITY
--   * roles restaurant_app (tenant, RLS enforced) and restaurant_platform (BYPASSRLS)
--     are created by migrate.Bootstrap before this migration runs.

-- +goose StatementBegin
CREATE FUNCTION app_merchant() RETURNS uuid LANGUAGE sql STABLE AS
$$ SELECT nullif(current_setting('app.merchant_id', true), '')::uuid $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION forbid_mutation() RETURNS trigger LANGUAGE plpgsql AS
$$ BEGIN RAISE EXCEPTION '% on % is not allowed (append-only)', TG_OP, TG_TABLE_NAME USING ERRCODE = '55000'; END $$;
-- +goose StatementEnd

-- Global (non-tenant) tables ------------------------------------------------
CREATE TABLE users (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email text NOT NULL,
  phone text,
  name text NOT NULL,
  password_hash text NOT NULL,
  is_platform_admin boolean NOT NULL DEFAULT false,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email_uq ON users (lower(email));

CREATE TABLE refresh_tokens (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  membership_id uuid,
  family_id uuid NOT NULL,
  token_hash text NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  used_at timestamptz,
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX refresh_tokens_family ON refresh_tokens(family_id);

CREATE TABLE plans (
  code text PRIMARY KEY,
  name text NOT NULL,
  monthly_price_cents bigint NOT NULL DEFAULT 0,
  max_branches int NOT NULL DEFAULT 1,
  modules text[] NOT NULL DEFAULT '{}'
);
INSERT INTO plans (code, name, monthly_price_cents, max_branches, modules)
VALUES ('starter','Starter',0,1,'{pos,kds,inventory}'),
       ('growth','Growth',19900,5,'{pos,kds,inventory,reports}');

-- Tenant tables -------------------------------------------------------------
CREATE TABLE merchants (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL,
  slug text NOT NULL UNIQUE,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','active','suspended')),
  plan_code text NOT NULL DEFAULT 'starter' REFERENCES plans(code),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE branches (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  address text NOT NULL DEFAULT '',
  timezone text NOT NULL DEFAULT 'Asia/Kuala_Lumpur',
  currency text NOT NULL DEFAULT 'MYR',
  opening_hours jsonb NOT NULL DEFAULT '{}',
  tax_rate_bps int NOT NULL DEFAULT 0 CHECK (tax_rate_bps BETWEEN 0 AND 10000),
  service_charge_bps int NOT NULL DEFAULT 0 CHECK (service_charge_bps BETWEEN 0 AND 10000),
  tax_inclusive boolean NOT NULL DEFAULT false,
  tax_label text NOT NULL DEFAULT 'SST',
  rounding_enabled boolean NOT NULL DEFAULT true,   -- Malaysian 5-sen rounding on the bill total
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE roles (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  permissions text[] NOT NULL DEFAULT '{}',
  is_system boolean NOT NULL DEFAULT false,
  UNIQUE (merchant_id, name)
);

CREATE TABLE memberships (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  user_id uuid NOT NULL REFERENCES users(id),
  role_id uuid NOT NULL REFERENCES roles(id),
  branch_id uuid REFERENCES branches(id),           -- NULL = all branches
  staff_code text,
  pin_hash text,
  pin_failed int NOT NULL DEFAULT 0,
  pin_locked_until timestamptz,
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX memberships_staff_code_uq ON memberships (merchant_id, staff_code) WHERE staff_code IS NOT NULL;
CREATE UNIQUE INDEX memberships_user_role_branch_uq ON memberships (merchant_id, user_id, role_id, coalesce(branch_id, '00000000-0000-0000-0000-000000000000'::uuid));
CREATE INDEX memberships_user ON memberships(user_id);

CREATE TABLE audit_log (
  id bigserial PRIMARY KEY,
  merchant_id uuid REFERENCES merchants(id),
  actor_user_id uuid,
  actor_membership_id uuid,
  action text NOT NULL,
  entity_type text NOT NULL,
  entity_id text NOT NULL DEFAULT '',
  before jsonb,
  after jsonb,
  meta jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_merchant_time ON audit_log(merchant_id, created_at DESC);
CREATE TRIGGER audit_log_append_only BEFORE UPDATE OR DELETE ON audit_log
  FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

CREATE TABLE outbox (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  topic text NOT NULL,
  payload jsonb NOT NULL,
  attempts int NOT NULL DEFAULT 0,
  last_error text,
  available_at timestamptz NOT NULL DEFAULT now(),
  processed_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX outbox_pending ON outbox(available_at) WHERE processed_at IS NULL;

-- Row level security --------------------------------------------------------
-- merchants is keyed on its own id; every other tenant table on merchant_id.
ALTER TABLE merchants ENABLE ROW LEVEL SECURITY;
ALTER TABLE merchants FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON merchants
  USING (id = app_merchant()) WITH CHECK (id = app_merchant());

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['branches','roles','memberships','audit_log','outbox'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant())', t);
  END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE outbox, audit_log, memberships, roles, branches, merchants, plans, refresh_tokens, users CASCADE;
DROP FUNCTION forbid_mutation();
DROP FUNCTION app_merchant();
