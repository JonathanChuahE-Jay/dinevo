-- +goose Up
-- Phase 5: gift cards, meal subscriptions, surplus food, catering, recruitment, procurement marketplace,
-- platform-wide rewards, white-label branding.

INSERT INTO addons(code,name,monthly_price_cents,modules) VALUES
 ('giftcards','Gift cards',1900,'{giftcards}'),
 ('subscriptions','Meal subscriptions',2900,'{subscriptions}'),
 ('catering','Catering & events',2900,'{catering}'),
 ('recruitment','Recruitment',1900,'{recruitment}'),
 ('surplus','Surplus food offers',1900,'{surplus}'),
 ('procurement','Supplier & equipment marketplace',2900,'{procurement}');
UPDATE plans SET modules = modules || ARRAY['giftcards','subscriptions','catering','recruitment','surplus','procurement']::text[] WHERE code='scale';
UPDATE roles SET permissions = permissions || ARRAY['giftcard.manage','subscription.manage','catering.manage','recruitment.manage','surplus.manage','procurement.manage']::text[]
  WHERE is_system AND name='manager' AND NOT permissions @> ARRAY['giftcard.manage'];
UPDATE roles SET permissions = permissions || ARRAY['giftcard.redeem','subscription.redeem','surplus.collect']::text[]
  WHERE is_system AND name IN ('manager','cashier') AND NOT permissions @> ARRAY['giftcard.redeem'];

ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_entry_type_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_entry_type_check CHECK (entry_type IN
  ('payment','refund','discount','fee','cash_in','cash_out','deposit','deposit_refund','gift_card_sale','subscription_sale','commission','surplus_sale','surplus_refund','catering_deposit','catering_refund'));

-- Gift cards -------------------------------------------------------------------------------
CREATE TABLE gift_cards (
  id uuid PRIMARY KEY,                                   -- client generated (idempotent purchase)
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  code_hash text NOT NULL UNIQUE,
  code_enc bytea NOT NULL,                               -- AES-GCM, so the purchaser can re-read their code
  code_last4 text NOT NULL,
  initial_cents bigint NOT NULL CHECK (initial_cents > 0),
  balance_cents bigint NOT NULL CHECK (balance_cents >= 0),
  currency text NOT NULL DEFAULT 'MYR',
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','void')),
  purchaser_customer_id uuid REFERENCES customers(id),
  recipient_name text NOT NULL DEFAULT '',
  message text NOT NULL DEFAULT '' CHECK (length(message) <= 300),
  expires_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (balance_cents <= initial_cents)
);
CREATE TABLE gift_card_ledger (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  card_id uuid NOT NULL REFERENCES gift_cards(id),
  kind text NOT NULL CHECK (kind IN ('issue','redeem','refund','adjust','void')),
  amount_cents bigint NOT NULL,                          -- + adds value, - removes
  order_id uuid,
  payment_id uuid,
  memo text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX gift_redeem_once ON gift_card_ledger(payment_id) WHERE kind = 'redeem';
CREATE TRIGGER gift_card_ledger_append_only BEFORE UPDATE OR DELETE ON gift_card_ledger FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- Meal subscriptions ------------------------------------------------------------------------
CREATE TABLE subscription_plans (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  price_cents bigint NOT NULL CHECK (price_cents > 0),
  meals_per_period int NOT NULL CHECK (meals_per_period > 0),
  max_meal_value_cents bigint NOT NULL CHECK (max_meal_value_cents > 0),
  period_days int NOT NULL DEFAULT 30 CHECK (period_days BETWEEN 7 AND 366),
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE subscriptions (
  id uuid PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  plan_id uuid NOT NULL REFERENCES subscription_plans(id),
  customer_id uuid NOT NULL REFERENCES customers(id),
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','past_due','cancelled')),
  credits int NOT NULL DEFAULT 0 CHECK (credits >= 0),
  period_start timestamptz NOT NULL,
  period_end timestamptz NOT NULL,
  method text NOT NULL,
  payment_ref text NOT NULL DEFAULT '',
  failed_attempts int NOT NULL DEFAULT 0,
  next_charge_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  cancelled_at timestamptz
);
CREATE UNIQUE INDEX subscriptions_one_active ON subscriptions(plan_id, customer_id) WHERE status IN ('active','past_due');
CREATE TABLE subscription_events (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  subscription_id uuid NOT NULL REFERENCES subscriptions(id),
  kind text NOT NULL CHECK (kind IN ('charge','redeem','renew','fail','cancel','reverse')),
  credits int NOT NULL DEFAULT 0,
  amount_cents bigint NOT NULL DEFAULT 0,
  order_id uuid,
  payment_id uuid,
  memo text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX subscription_redeem_once ON subscription_events(payment_id) WHERE kind = 'redeem';
CREATE TRIGGER subscription_events_append_only BEFORE UPDATE OR DELETE ON subscription_events FOR EACH ROW EXECUTE FUNCTION forbid_mutation();
CREATE TABLE redeem_tokens (                              -- short-lived proof that the customer is at the till
  token text PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  subscription_id uuid NOT NULL REFERENCES subscriptions(id),
  expires_at timestamptz NOT NULL,
  used_at timestamptz
);

-- Surplus food ----------------------------------------------------------------------------------
CREATE TABLE surplus_offers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  title text NOT NULL,
  description text NOT NULL DEFAULT '',
  original_cents bigint NOT NULL CHECK (original_cents > 0),
  price_cents bigint NOT NULL CHECK (price_cents > 0),
  qty_total int NOT NULL CHECK (qty_total > 0),
  qty_left int NOT NULL CHECK (qty_left >= 0),
  pickup_from timestamptz NOT NULL,
  pickup_until timestamptz NOT NULL,
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (price_cents <= original_cents AND qty_left <= qty_total AND pickup_until > pickup_from)
);
CREATE TABLE surplus_claims (
  id uuid PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  offer_id uuid NOT NULL REFERENCES surplus_offers(id),
  customer_id uuid NOT NULL REFERENCES customers(id),
  qty int NOT NULL CHECK (qty BETWEEN 1 AND 5),
  amount_cents bigint NOT NULL,
  status text NOT NULL DEFAULT 'reserved' CHECK (status IN ('reserved','collected','cancelled','expired')),
  pickup_code text NOT NULL,
  method text NOT NULL,
  payment_ref text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX surplus_code_uq ON surplus_claims(merchant_id, pickup_code) WHERE status = 'reserved';

-- Catering & events -------------------------------------------------------------------------------
CREATE TABLE catering_packages (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  price_per_head_cents bigint NOT NULL CHECK (price_per_head_cents > 0),
  min_pax int NOT NULL DEFAULT 10 CHECK (min_pax > 0),
  max_pax int NOT NULL DEFAULT 500 CHECK (max_pax >= min_pax),
  lead_days int NOT NULL DEFAULT 3 CHECK (lead_days >= 0),
  active boolean NOT NULL DEFAULT true
);
CREATE TABLE catering_requests (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid REFERENCES branches(id),
  customer_id uuid NOT NULL REFERENCES customers(id),
  package_id uuid REFERENCES catering_packages(id),
  kind text NOT NULL CHECK (kind IN ('catering','private_dining','event')),
  event_at timestamptz NOT NULL,
  pax int NOT NULL CHECK (pax > 0),
  contact_name text NOT NULL,
  contact_phone text NOT NULL,
  notes text NOT NULL DEFAULT '' CHECK (length(notes) <= 2000),
  quote_cents bigint,
  deposit_cents bigint NOT NULL DEFAULT 0,
  deposit_status text NOT NULL DEFAULT 'none' CHECK (deposit_status IN ('none','held','refunded','forfeited')),
  deposit_ref text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'requested' CHECK (status IN ('requested','quoted','accepted','declined','cancelled','completed')),
  created_at timestamptz NOT NULL DEFAULT now()
);

-- Recruitment ----------------------------------------------------------------------------------------
CREATE TABLE job_posts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid REFERENCES branches(id),
  title text NOT NULL,
  description text NOT NULL DEFAULT '' CHECK (length(description) <= 5000),
  employment_type text NOT NULL DEFAULT 'full_time' CHECK (employment_type IN ('full_time','part_time','contract','internship')),
  pay_min_cents bigint CHECK (pay_min_cents >= 0),
  pay_max_cents bigint CHECK (pay_max_cents >= 0),
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
  closes_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (pay_max_cents IS NULL OR pay_min_cents IS NULL OR pay_max_cents >= pay_min_cents)
);
CREATE TABLE job_applications (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  job_id uuid NOT NULL REFERENCES job_posts(id),
  customer_id uuid REFERENCES customers(id),
  name text NOT NULL,
  email text NOT NULL,
  phone text NOT NULL DEFAULT '',
  message text NOT NULL DEFAULT '' CHECK (length(message) <= 4000),
  status text NOT NULL DEFAULT 'new' CHECK (status IN ('new','shortlisted','rejected','hired','withdrawn')),
  manage_token text NOT NULL DEFAULT replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX job_applications_once ON job_applications(job_id, lower(email)) WHERE status <> 'withdrawn';

-- Procurement marketplace (vendors are global; purchase orders are tenant data) -----------------------
CREATE TABLE vendors (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('supplier','equipment')),
  owner_user_id uuid NOT NULL REFERENCES users(id),
  contact_email text NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','suspended')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE vendor_listings (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  vendor_id uuid NOT NULL REFERENCES vendors(id),
  title text NOT NULL,
  description text NOT NULL DEFAULT '',
  category text NOT NULL DEFAULT 'general',
  unit text NOT NULL DEFAULT 'unit',
  price_cents bigint NOT NULL CHECK (price_cents >= 0),
  min_qty int NOT NULL DEFAULT 1 CHECK (min_qty > 0),
  stock_qty int CHECK (stock_qty >= 0),                  -- NULL = made to order / unlimited
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE purchase_orders (
  id uuid PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  vendor_id uuid NOT NULL REFERENCES vendors(id),
  status text NOT NULL DEFAULT 'requested' CHECK (status IN ('requested','accepted','rejected','shipped','delivered','cancelled')),
  total_cents bigint NOT NULL CHECK (total_cents >= 0),
  note text NOT NULL DEFAULT '',
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  delivered_at timestamptz,
  received boolean NOT NULL DEFAULT false
);
CREATE TABLE purchase_order_lines (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  po_id uuid NOT NULL REFERENCES purchase_orders(id),
  listing_id uuid NOT NULL REFERENCES vendor_listings(id),
  title text NOT NULL,
  unit text NOT NULL,
  qty int NOT NULL CHECK (qty > 0),
  unit_price_cents bigint NOT NULL CHECK (unit_price_cents >= 0)
);

-- Platform-wide rewards ---------------------------------------------------------------------------------
CREATE TABLE platform_settings (
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  points_per_rm numeric(8,2) NOT NULL DEFAULT 1 CHECK (points_per_rm >= 0),
  point_value_cents numeric(8,2) NOT NULL DEFAULT 1 CHECK (point_value_cents >= 0),
  CHECK (points_per_rm * point_value_cents <= 100)
);
INSERT INTO platform_settings DEFAULT VALUES;
CREATE TABLE platform_points (                             -- per customer, per issuing merchant (who funds the value)
  customer_id uuid NOT NULL REFERENCES customers(id),
  issuer_merchant_id uuid NOT NULL REFERENCES merchants(id),
  points bigint NOT NULL DEFAULT 0 CHECK (points >= 0),
  PRIMARY KEY (customer_id, issuer_merchant_id)
);
CREATE TABLE platform_points_ledger (
  id bigserial PRIMARY KEY,
  customer_id uuid NOT NULL REFERENCES customers(id),
  issuer_merchant_id uuid NOT NULL REFERENCES merchants(id),
  redeemer_merchant_id uuid REFERENCES merchants(id),
  kind text NOT NULL CHECK (kind IN ('earn','redeem','reverse','restore')),
  points bigint NOT NULL,
  value_cents bigint NOT NULL DEFAULT 0,
  order_id uuid,
  payment_id uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX platform_earn_once ON platform_points_ledger(order_id, issuer_merchant_id) WHERE kind = 'earn';
CREATE INDEX platform_points_ledger_payment ON platform_points_ledger(payment_id) WHERE kind = 'redeem';
CREATE TRIGGER platform_points_ledger_append_only BEFORE UPDATE OR DELETE ON platform_points_ledger FOR EACH ROW EXECUTE FUNCTION forbid_mutation();
-- What one merchant owes another for cross-merchant redemptions (settled with payouts).
CREATE TABLE reward_cross (
  id bigserial PRIMARY KEY,
  issuer_merchant_id uuid NOT NULL REFERENCES merchants(id),
  redeemer_merchant_id uuid NOT NULL REFERENCES merchants(id),
  value_cents bigint NOT NULL,                             -- negative rows reverse earlier ones
  payment_id uuid,
  settlement_id uuid,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (issuer_merchant_id <> redeemer_merchant_id)
);
ALTER TABLE settlements ADD COLUMN reward_net_cents bigint NOT NULL DEFAULT 0;   -- + credit to redeemer, - debit to issuer
ALTER TABLE settlements ADD COLUMN other_online_cents bigint NOT NULL DEFAULT 0; -- deposits, gift cards, subscriptions, surplus

-- White-label branding & deployment mode ------------------------------------------------------------------
CREATE TABLE branding (
  merchant_id uuid PRIMARY KEY REFERENCES merchants(id),
  app_name text NOT NULL DEFAULT '',
  primary_colour text NOT NULL DEFAULT '#2563eb' CHECK (primary_colour ~ '^#[0-9a-fA-F]{6}$'),
  logo_url text NOT NULL DEFAULT '',
  support_email text NOT NULL DEFAULT '',
  hide_platform_brand boolean NOT NULL DEFAULT false
);
ALTER TABLE merchants ADD COLUMN deployment_mode text NOT NULL DEFAULT 'shared' CHECK (deployment_mode IN ('shared','dedicated','white_label'));

-- RLS ---------------------------------------------------------------------------------------------------------
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['gift_cards','gift_card_ledger','subscription_plans','subscriptions','subscription_events','redeem_tokens','surplus_offers',
    'surplus_claims','catering_packages','catering_requests','job_posts','job_applications','purchase_orders','purchase_order_lines','branding'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant())', t);
  END LOOP;
END $$;
-- +goose StatementEnd
-- Global / customer-scoped / platform-owned tables: unreachable by the tenant role.
REVOKE ALL ON vendors, vendor_listings, platform_settings, platform_points, platform_points_ledger, reward_cross FROM restaurant_app;
-- Tenants cannot rewrite what customers redeemed or what the platform owes.
REVOKE UPDATE, DELETE ON platform_points_ledger FROM restaurant_platform;

-- +goose Down
ALTER TABLE merchants DROP COLUMN deployment_mode;
ALTER TABLE settlements DROP COLUMN reward_net_cents, DROP COLUMN other_online_cents;
DROP TABLE branding, reward_cross, platform_points_ledger, platform_points, platform_settings, purchase_order_lines, purchase_orders, vendor_listings, vendors,
  job_applications, job_posts, catering_requests, catering_packages, surplus_claims, surplus_offers, redeem_tokens, subscription_events, subscriptions,
  subscription_plans, gift_card_ledger, gift_cards CASCADE;
