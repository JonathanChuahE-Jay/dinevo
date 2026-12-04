-- +goose Up
-- Phase 3: AI usage/cache, group sessions, website builder, domains, forecasting inputs.

-- AI ------------------------------------------------------------------------------------
CREATE TABLE ai_usage (
  id bigserial PRIMARY KEY,
  merchant_id uuid REFERENCES merchants(id),
  customer_id uuid REFERENCES customers(id),
  feature text NOT NULL,
  provider text NOT NULL,
  input_chars int NOT NULL DEFAULT 0,
  output_chars int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ai_usage_merchant_day ON ai_usage(merchant_id, created_at);

-- Cached translations/descriptions keyed by content hash so repeated requests cost nothing.
CREATE TABLE ai_translations (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  item_id uuid NOT NULL REFERENCES menu_items(id) ON DELETE CASCADE,
  locale text NOT NULL,
  source_hash text NOT NULL,
  name text NOT NULL,
  description text NOT NULL,
  provider text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (item_id, locale)
);

-- Group ordering sessions (diners with different preferences) -------------------------
CREATE TABLE group_sessions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code text NOT NULL UNIQUE DEFAULT upper(substr(replace(gen_random_uuid()::text, '-', ''), 1, 6)),
  host_customer_id uuid NOT NULL REFERENCES customers(id),
  merchant_id uuid REFERENCES merchants(id),
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE group_members (
  session_id uuid NOT NULL REFERENCES group_sessions(id) ON DELETE CASCADE,
  customer_id uuid NOT NULL REFERENCES customers(id),
  avoid_allergens text[] NOT NULL DEFAULT '{}',
  diet text[] NOT NULL DEFAULT '{}',
  max_price_cents bigint,
  joined_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (session_id, customer_id)
);
REVOKE ALL ON group_sessions, group_members FROM restaurant_app;

-- Website builder & domains -------------------------------------------------------------
CREATE TABLE websites (
  merchant_id uuid PRIMARY KEY REFERENCES merchants(id),
  subdomain text NOT NULL UNIQUE CHECK (subdomain ~ '^[a-z0-9]([a-z0-9-]{1,38}[a-z0-9])$'),
  published boolean NOT NULL DEFAULT false,
  template text NOT NULL DEFAULT 'classic' CHECK (template IN ('classic','modern','minimal')),
  theme jsonb NOT NULL DEFAULT '{}',
  sections jsonb NOT NULL DEFAULT '[]',
  locales text[] NOT NULL DEFAULT '{en}',
  analytics_enabled boolean NOT NULL DEFAULT true,
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE website_domains (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  domain text NOT NULL UNIQUE CHECK (domain = lower(domain) AND domain ~ '^[a-z0-9.-]+\.[a-z]{2,}$'),
  verify_token text NOT NULL DEFAULT replace(gen_random_uuid()::text, '-', ''),
  status text NOT NULL DEFAULT 'pending_dns' CHECK (status IN ('pending_dns','verified','ssl_pending','active','failed')),
  ssl_expires_at timestamptz,
  last_checked_at timestamptz,
  purchased boolean NOT NULL DEFAULT false,
  renews_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE website_events (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  day date NOT NULL DEFAULT current_date,
  kind text NOT NULL CHECK (kind IN ('view','order_click','reserve_click')),
  path text NOT NULL DEFAULT '/',
  n int NOT NULL DEFAULT 1,
  UNIQUE (merchant_id, day, kind, path)
);

-- Forecast snapshots (cache of computed insights) -------------------------------------------
CREATE TABLE insight_snapshots (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid REFERENCES branches(id),
  kind text NOT NULL,
  data jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX insight_snapshots_lookup ON insight_snapshots(merchant_id, kind, created_at DESC);

-- Merchant-side cost fields for recipe costing/profitability ------------------------------------
ALTER TABLE branches ADD COLUMN locales text[] NOT NULL DEFAULT '{en}';

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['ai_usage','ai_translations','websites','website_domains','website_events','insight_snapshots'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant())', t);
  END LOOP;
END $$;
-- +goose StatementEnd

UPDATE roles SET permissions = permissions || ARRAY['ai.use','website.manage','insights.view']::text[]
  WHERE is_system AND name = 'manager' AND NOT permissions @> ARRAY['ai.use'];

-- +goose Down
ALTER TABLE branches DROP COLUMN locales;
DROP TABLE insight_snapshots, website_events, website_domains, websites, group_members, group_sessions, ai_translations, ai_usage;
