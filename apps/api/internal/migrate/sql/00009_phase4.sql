-- +goose Up
-- Phase 4: subscriptions/entitlements, commissions & settlements, e-invoice, webhooks/integrations.

-- Plans get a price per module add-on and usage limits ------------------------------------
ALTER TABLE plans ADD COLUMN max_staff int NOT NULL DEFAULT 5 CHECK (max_staff > 0);
ALTER TABLE plans ADD COLUMN commission_bps int NOT NULL DEFAULT 0 CHECK (commission_bps BETWEEN 0 AND 3000);
ALTER TABLE plans ADD COLUMN included_orders int;   -- NULL = unlimited
CREATE TABLE addons (
  code text PRIMARY KEY,
  name text NOT NULL,
  monthly_price_cents bigint NOT NULL DEFAULT 0 CHECK (monthly_price_cents >= 0),
  modules text[] NOT NULL DEFAULT '{}'
);
INSERT INTO addons(code,name,monthly_price_cents,modules) VALUES
 ('marketplace','Marketplace listing & online ordering',4900,'{marketplace,qr,reservations}'),
 ('loyalty','Loyalty & marketing',3900,'{loyalty,campaigns,messaging}'),
 ('ai','AI assistant & insights',5900,'{ai,insights}'),
 ('website','Website builder & domains',2900,'{website}');
UPDATE plans SET max_staff = 5, commission_bps = 0 WHERE code='starter';
UPDATE plans SET max_staff = 30, commission_bps = 0 WHERE code='growth';
INSERT INTO plans(code,name,monthly_price_cents,max_branches,modules,max_staff,commission_bps) VALUES
 ('scale','Scale',49900,50,'{pos,kds,inventory,reports,marketplace,qr,reservations,loyalty,campaigns,messaging,ai,insights,website}',500,0)
 ON CONFLICT DO NOTHING;
UPDATE plans SET modules='{pos,kds,inventory,reports}' WHERE code='growth';

CREATE TABLE merchant_addons (
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  addon_code text NOT NULL REFERENCES addons(code),
  active boolean NOT NULL DEFAULT true,
  since timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (merchant_id, addon_code)
);
ALTER TABLE merchants ADD COLUMN trial_ends_at timestamptz;
ALTER TABLE merchants ADD COLUMN commission_bps_override int CHECK (commission_bps_override BETWEEN 0 AND 3000);

CREATE TABLE invoices (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  period_start date NOT NULL,
  period_end date NOT NULL,
  number text NOT NULL UNIQUE,
  subtotal_cents bigint NOT NULL,
  tax_cents bigint NOT NULL DEFAULT 0,
  total_cents bigint NOT NULL,
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','paid','void')),
  lines jsonb NOT NULL DEFAULT '[]',
  created_at timestamptz NOT NULL DEFAULT now(),
  paid_at timestamptz,
  UNIQUE (merchant_id, period_start)
);

-- Platform commission on online orders ----------------------------------------------------
CREATE TABLE commissions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  order_id uuid NOT NULL REFERENCES orders(id) UNIQUE,
  base_cents bigint NOT NULL,
  rate_bps int NOT NULL,
  commission_cents bigint NOT NULL,
  reversed_cents bigint NOT NULL DEFAULT 0 CHECK (reversed_cents >= 0),
  settlement_id uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commissions_unsettled ON commissions(merchant_id) WHERE settlement_id IS NULL;

CREATE TABLE settlements (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  period_start date NOT NULL,
  period_end date NOT NULL,
  gross_online_cents bigint NOT NULL,         -- gateway money collected on the merchant's behalf
  refunds_cents bigint NOT NULL DEFAULT 0,
  commission_cents bigint NOT NULL DEFAULT 0,
  subscription_cents bigint NOT NULL DEFAULT 0,
  net_payout_cents bigint NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','paid','failed')),
  payout_ref text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  paid_at timestamptz,
  UNIQUE (merchant_id, period_start, period_end)
);
ALTER TABLE commissions ADD CONSTRAINT commissions_settlement_fk FOREIGN KEY (settlement_id) REFERENCES settlements(id);

-- Provider reconciliation: what the gateway says vs what we booked ---------------------------
CREATE TABLE gateway_reports (
  id bigserial PRIMARY KEY,
  provider text NOT NULL,
  report_date date NOT NULL,
  provider_ref text NOT NULL,
  amount_cents bigint NOT NULL,
  kind text NOT NULL CHECK (kind IN ('charge','refund','fee','payout')),
  matched_payment_id uuid,
  status text NOT NULL DEFAULT 'unmatched' CHECK (status IN ('matched','unmatched','amount_mismatch')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (provider, provider_ref, kind)
);

-- E-invoice (LHDN MyInvois) ---------------------------------------------------------------------
CREATE TABLE einvoice_settings (
  merchant_id uuid PRIMARY KEY REFERENCES merchants(id),
  enabled boolean NOT NULL DEFAULT false,
  tin text NOT NULL DEFAULT '',                -- tax identification number
  brn text NOT NULL DEFAULT '',                -- business registration number
  msic_code text NOT NULL DEFAULT '56101',
  sst_registration text NOT NULL DEFAULT '',
  legal_name text NOT NULL DEFAULT '',
  address text NOT NULL DEFAULT '',
  consolidated_b2c boolean NOT NULL DEFAULT true
);
CREATE TABLE einvoices (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  order_id uuid REFERENCES orders(id),
  kind text NOT NULL CHECK (kind IN ('invoice','consolidated','credit_note')),
  period date,
  buyer_tin text NOT NULL DEFAULT 'EI00000000010',   -- general public TIN per LHDN guidance
  buyer_name text NOT NULL DEFAULT 'General Public',
  total_cents bigint NOT NULL,
  tax_cents bigint NOT NULL DEFAULT 0,
  document jsonb NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','submitted','valid','invalid','cancelled')),
  submission_uid text NOT NULL DEFAULT '',
  validation_url text NOT NULL DEFAULT '',
  error text NOT NULL DEFAULT '',
  attempts int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  submitted_at timestamptz
);
CREATE UNIQUE INDEX einvoices_order_once ON einvoices(order_id) WHERE kind = 'invoice';
CREATE UNIQUE INDEX einvoices_period_once ON einvoices(merchant_id, period) WHERE kind = 'consolidated';

-- Webhooks & API keys -----------------------------------------------------------------------------
CREATE TABLE api_keys (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  prefix text NOT NULL,
  key_hash text NOT NULL UNIQUE,
  scopes text[] NOT NULL DEFAULT '{read}',
  active boolean NOT NULL DEFAULT true,
  last_used_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE webhook_endpoints (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  url text NOT NULL CHECK (url LIKE 'https://%'),
  secret text NOT NULL,
  events text[] NOT NULL DEFAULT '{}',
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE webhook_deliveries (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  endpoint_id uuid NOT NULL REFERENCES webhook_endpoints(id) ON DELETE CASCADE,
  event text NOT NULL,
  event_id text NOT NULL,
  payload jsonb NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','delivered','failed')),
  attempts int NOT NULL DEFAULT 0,
  response_code int,
  last_error text NOT NULL DEFAULT '',
  available_at timestamptz NOT NULL DEFAULT now(),
  delivered_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (endpoint_id, event_id)
);
CREATE INDEX webhook_pending ON webhook_deliveries(available_at) WHERE status = 'pending';

-- Support cases & disputes -------------------------------------------------------------------------
CREATE TABLE support_cases (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid REFERENCES merchants(id),
  customer_id uuid REFERENCES customers(id),
  kind text NOT NULL CHECK (kind IN ('support','dispute','abuse','review_report')),
  subject text NOT NULL,
  body text NOT NULL DEFAULT '',
  order_id uuid,
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','in_progress','resolved','rejected')),
  resolution text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  resolved_at timestamptz
);

-- Platform health: background job heartbeat ---------------------------------------------------------
CREATE TABLE job_runs (
  id bigserial PRIMARY KEY,
  job text NOT NULL,
  started_at timestamptz NOT NULL DEFAULT now(),
  finished_at timestamptz,
  ok boolean,
  detail text NOT NULL DEFAULT ''
);
CREATE INDEX job_runs_job ON job_runs(job, started_at DESC);

-- Tenant RLS on merchant-scoped tables -----------------------------------------------------------------
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['merchant_addons','invoices','commissions','settlements','einvoice_settings','einvoices','api_keys','webhook_endpoints','webhook_deliveries'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant())', t);
  END LOOP;
  -- support_cases: merchant_id is nullable (customer-only cases); tenants only see their own
  ALTER TABLE support_cases ENABLE ROW LEVEL SECURITY;
  ALTER TABLE support_cases FORCE ROW LEVEL SECURITY;
  CREATE POLICY tenant_isolation ON support_cases USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant());
END $$;
-- +goose StatementEnd

-- Platform-only tables (no merchant_id): never exposed to the tenant role.
REVOKE ALL ON gateway_reports, job_runs, addons FROM restaurant_app;
GRANT SELECT ON addons TO restaurant_app;
-- Tenants may read but never write their own invoices/settlements/commissions (platform computes them).
REVOKE INSERT, UPDATE, DELETE ON invoices, settlements, commissions, merchant_addons FROM restaurant_app;
REVOKE UPDATE, DELETE ON invoices FROM restaurant_platform;
GRANT UPDATE (status, paid_at) ON invoices TO restaurant_platform;

UPDATE roles SET permissions = permissions || ARRAY['billing.view','einvoice.manage','support.create']::text[]
  WHERE is_system AND name = 'manager' AND NOT permissions @> ARRAY['billing.view'];

-- +goose Down
DROP TABLE job_runs, support_cases, webhook_deliveries, webhook_endpoints, api_keys, einvoices, einvoice_settings, gateway_reports,
  commissions, settlements, invoices, merchant_addons, addons CASCADE;
ALTER TABLE merchants DROP COLUMN trial_ends_at, DROP COLUMN commission_bps_override;
ALTER TABLE plans DROP COLUMN max_staff, DROP COLUMN commission_bps, DROP COLUMN included_orders;
