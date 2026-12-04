-- +goose Up
-- Phase 2: QR table sessions, reservations, queue, loyalty, vouchers, messaging, notifications, discovery, reviews.

-- New permissions for existing system roles --------------------------------------
UPDATE roles SET permissions = permissions || ARRAY['marketing.manage','reservation.manage','messaging.use','reviews.manage']::text[]
  WHERE is_system AND name = 'manager' AND NOT permissions @> ARRAY['marketing.manage'];
UPDATE roles SET permissions = permissions || ARRAY['reservation.manage','messaging.use']::text[]
  WHERE is_system AND name = 'cashier' AND NOT permissions @> ARRAY['reservation.manage'];

-- Public listing & discovery -------------------------------------------------------
CREATE TABLE merchant_profiles (
  merchant_id uuid PRIMARY KEY REFERENCES merchants(id),
  listed boolean NOT NULL DEFAULT false,          -- appears in public discovery
  description text NOT NULL DEFAULT '',
  cuisines text[] NOT NULL DEFAULT '{}',
  price_level int NOT NULL DEFAULT 2 CHECK (price_level BETWEEN 1 AND 4),
  phone text NOT NULL DEFAULT '',
  website text NOT NULL DEFAULT '',
  logo_url text NOT NULL DEFAULT '',
  cover_url text NOT NULL DEFAULT '',
  halal_status text NOT NULL DEFAULT 'unknown' CHECK (halal_status IN ('unknown','certified','muslim_owned','non_halal')),
  accepts_online_orders boolean NOT NULL DEFAULT false,
  updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE branches ADD COLUMN lat double precision CHECK (lat BETWEEN -90 AND 90);
ALTER TABLE branches ADD COLUMN lng double precision CHECK (lng BETWEEN -180 AND 180);
ALTER TABLE menu_items ADD COLUMN dietary text[] NOT NULL DEFAULT '{}';   -- merchant-declared: vegetarian, vegan, halal ...
CREATE INDEX menu_items_name_idx ON menu_items USING gin (to_tsvector('simple', name || ' ' || description));

-- QR table sessions (shared cart) ----------------------------------------------------
CREATE TABLE table_sessions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  table_id uuid NOT NULL REFERENCES dining_tables(id),
  order_id uuid REFERENCES orders(id),
  secret text NOT NULL UNIQUE DEFAULT substr(replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''), 1, 36),
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
  created_at timestamptz NOT NULL DEFAULT now(),
  closed_at timestamptz
);
CREATE UNIQUE INDEX table_sessions_one_open ON table_sessions(table_id) WHERE status = 'open';

CREATE TABLE split_shares (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  order_id uuid NOT NULL REFERENCES orders(id),
  label text NOT NULL,
  amount_cents bigint NOT NULL CHECK (amount_cents > 0),
  payment_id uuid REFERENCES payments(id),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX split_shares_order ON split_shares(order_id);

-- Reservations, waitlist -----------------------------------------------------------------
CREATE TABLE booking_settings (
  branch_id uuid PRIMARY KEY REFERENCES branches(id),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  enabled boolean NOT NULL DEFAULT false,
  slot_minutes int NOT NULL DEFAULT 30 CHECK (slot_minutes BETWEEN 10 AND 240),
  default_duration_min int NOT NULL DEFAULT 90 CHECK (default_duration_min BETWEEN 15 AND 480),
  max_covers_per_slot int NOT NULL DEFAULT 20 CHECK (max_covers_per_slot > 0),
  max_party_size int NOT NULL DEFAULT 10 CHECK (max_party_size > 0),
  min_notice_minutes int NOT NULL DEFAULT 60,
  horizon_days int NOT NULL DEFAULT 30,
  deposit_per_head_cents bigint NOT NULL DEFAULT 0 CHECK (deposit_per_head_cents >= 0),
  open_time time NOT NULL DEFAULT '11:00',
  close_time time NOT NULL DEFAULT '22:00',
  avg_turn_minutes int NOT NULL DEFAULT 10    -- queue estimate: minutes per party ahead
);

CREATE TABLE reservations (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  customer_id uuid REFERENCES customers(id),
  guest_name text NOT NULL,
  guest_phone text NOT NULL DEFAULT '',
  party_size int NOT NULL CHECK (party_size > 0),
  starts_at timestamptz NOT NULL,
  duration_min int NOT NULL CHECK (duration_min > 0),
  status text NOT NULL DEFAULT 'confirmed' CHECK (status IN ('pending_deposit','confirmed','seated','completed','cancelled','no_show')),
  table_id uuid REFERENCES dining_tables(id),
  deposit_cents bigint NOT NULL DEFAULT 0,
  deposit_payment_ref text NOT NULL DEFAULT '',
  notes text NOT NULL DEFAULT '',
  manage_token text NOT NULL DEFAULT substr(replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''), 1, 24),
  created_at timestamptz NOT NULL DEFAULT now(),
  cancelled_at timestamptz
);
CREATE INDEX reservations_branch_time ON reservations(branch_id, starts_at);
CREATE INDEX reservations_customer ON reservations(customer_id) WHERE customer_id IS NOT NULL;

CREATE TABLE waitlist_entries (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  customer_id uuid REFERENCES customers(id),
  guest_name text NOT NULL,
  guest_phone text NOT NULL DEFAULT '',
  party_size int NOT NULL CHECK (party_size > 0),
  business_day date NOT NULL,
  ticket_no int NOT NULL,
  status text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting','called','seated','left','no_show')),
  token text NOT NULL DEFAULT substr(replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''), 1, 24),
  created_at timestamptz NOT NULL DEFAULT now(),
  called_at timestamptz,
  UNIQUE (branch_id, business_day, ticket_no)
);
CREATE INDEX waitlist_active ON waitlist_entries(branch_id, created_at) WHERE status IN ('waiting','called');

-- Loyalty ---------------------------------------------------------------------------------
CREATE TABLE loyalty_programs (
  merchant_id uuid PRIMARY KEY REFERENCES merchants(id),
  enabled boolean NOT NULL DEFAULT false,
  points_per_rm numeric(8,2) NOT NULL DEFAULT 1 CHECK (points_per_rm >= 0),
  point_value_cents numeric(8,2) NOT NULL DEFAULT 1 CHECK (point_value_cents >= 0),    -- value of 1 point when redeemed
  stamp_min_spend_cents bigint NOT NULL DEFAULT 0,
  stamp_target int NOT NULL DEFAULT 0 CHECK (stamp_target >= 0),                       -- 0 = stamps off
  stamp_reward_voucher_cents bigint NOT NULL DEFAULT 0,
  platform_rewards boolean NOT NULL DEFAULT false                                       -- participates in platform-wide rewards (Phase 5)
);
CREATE TABLE loyalty_accounts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  customer_id uuid NOT NULL REFERENCES customers(id),
  points bigint NOT NULL DEFAULT 0 CHECK (points >= 0),
  stamps int NOT NULL DEFAULT 0 CHECK (stamps >= 0),
  tier text NOT NULL DEFAULT 'member',
  lifetime_spend_cents bigint NOT NULL DEFAULT 0,
  last_order_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (merchant_id, customer_id)
);
CREATE TABLE loyalty_ledger (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  account_id uuid NOT NULL REFERENCES loyalty_accounts(id),
  kind text NOT NULL CHECK (kind IN ('earn','redeem','adjust','reverse','stamp','stamp_reward','referral')),
  points bigint NOT NULL,
  stamps int NOT NULL DEFAULT 0,
  order_id uuid,
  payment_id uuid,
  memo text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX loyalty_earn_once ON loyalty_ledger(order_id) WHERE kind = 'earn';
CREATE UNIQUE INDEX loyalty_stamp_once ON loyalty_ledger(order_id) WHERE kind = 'stamp';
CREATE UNIQUE INDEX loyalty_redeem_once ON loyalty_ledger(payment_id) WHERE kind = 'redeem';
CREATE TRIGGER loyalty_ledger_append_only BEFORE UPDATE OR DELETE ON loyalty_ledger FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

CREATE TABLE vouchers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  code text NOT NULL,
  description text NOT NULL DEFAULT '',
  kind text NOT NULL CHECK (kind IN ('percent','fixed')),
  value bigint NOT NULL CHECK (value > 0),               -- bps for percent, sen for fixed
  min_spend_cents bigint NOT NULL DEFAULT 0,
  max_uses int,                                            -- NULL = unlimited
  used_count int NOT NULL DEFAULT 0,
  per_customer_limit int NOT NULL DEFAULT 1,
  customer_id uuid REFERENCES customers(id),               -- NULL = anyone; set = personal voucher
  starts_at timestamptz,
  expires_at timestamptz,
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (merchant_id, code),
  CHECK (kind <> 'percent' OR value <= 10000)
);
CREATE TABLE voucher_redemptions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  voucher_id uuid NOT NULL REFERENCES vouchers(id),
  customer_id uuid REFERENCES customers(id),
  order_id uuid NOT NULL REFERENCES orders(id),
  discount_cents bigint NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (voucher_id, order_id)
);

-- Messaging ---------------------------------------------------------------------------------
CREATE TABLE conversations (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  customer_id uuid NOT NULL REFERENCES customers(id),
  branch_id uuid REFERENCES branches(id),
  subject text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
  last_message_at timestamptz NOT NULL DEFAULT now(),
  unread_customer int NOT NULL DEFAULT 0,
  unread_merchant int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conversations_merchant ON conversations(merchant_id, last_message_at DESC);
CREATE INDEX conversations_customer ON conversations(customer_id, last_message_at DESC);
CREATE TABLE messages (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  conversation_id uuid NOT NULL REFERENCES conversations(id),
  sender_kind text NOT NULL CHECK (sender_kind IN ('customer','staff','system')),
  sender_id uuid,
  body text NOT NULL CHECK (length(body) BETWEEN 1 AND 4000),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX messages_conv ON messages(conversation_id, id);

-- Consent & notifications -------------------------------------------------------------------
CREATE TABLE consents (
  id bigserial PRIMARY KEY,
  customer_id uuid NOT NULL REFERENCES customers(id),
  merchant_id uuid REFERENCES merchants(id),              -- NULL = platform
  channel text NOT NULL CHECK (channel IN ('email','whatsapp','push','sms')),
  purpose text NOT NULL CHECK (purpose IN ('marketing','service')),
  granted boolean NOT NULL,
  source text NOT NULL DEFAULT 'app',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX consents_lookup ON consents(customer_id, merchant_id, channel, purpose, id DESC);
CREATE TRIGGER consents_append_only BEFORE UPDATE OR DELETE ON consents FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

CREATE TABLE push_tokens (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  customer_id uuid NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
  token text NOT NULL UNIQUE,
  platform text NOT NULL DEFAULT 'expo',
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE notifications (
  id bigserial PRIMARY KEY,
  merchant_id uuid REFERENCES merchants(id),
  customer_id uuid NOT NULL REFERENCES customers(id),
  channel text NOT NULL CHECK (channel IN ('email','whatsapp','push','sms')),
  purpose text NOT NULL DEFAULT 'service' CHECK (purpose IN ('marketing','service')),
  template text NOT NULL,
  payload jsonb NOT NULL DEFAULT '{}',
  dedupe_key text,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','sent','failed','skipped')),
  attempts int NOT NULL DEFAULT 0,
  last_error text NOT NULL DEFAULT '',
  available_at timestamptz NOT NULL DEFAULT now(),
  sent_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX notifications_dedupe ON notifications(dedupe_key, channel) WHERE dedupe_key IS NOT NULL;
CREATE INDEX notifications_pending ON notifications(available_at) WHERE status = 'pending';

-- Campaigns (basic automation) ----------------------------------------------------------------
CREATE TABLE campaigns (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  kind text NOT NULL CHECK (kind IN ('birthday','reengage','manual')),
  channel text NOT NULL DEFAULT 'push' CHECK (channel IN ('email','whatsapp','push','sms')),
  subject text NOT NULL DEFAULT '',
  body text NOT NULL,
  reengage_days int NOT NULL DEFAULT 30,
  voucher_cents bigint NOT NULL DEFAULT 0,                  -- optional personal voucher attached
  enabled boolean NOT NULL DEFAULT true,
  last_run_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE customers ADD COLUMN birthday date;

-- Reviews, favourites ---------------------------------------------------------------------------------
CREATE TABLE reviews (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  customer_id uuid NOT NULL REFERENCES customers(id),
  order_id uuid NOT NULL REFERENCES orders(id) UNIQUE,      -- one review per verified order
  rating int NOT NULL CHECK (rating BETWEEN 1 AND 5),
  body text NOT NULL DEFAULT '' CHECK (length(body) <= 2000),
  status text NOT NULL DEFAULT 'published' CHECK (status IN ('published','hidden')),
  reply text NOT NULL DEFAULT '',
  replied_at timestamptz,
  flagged boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reviews_merchant ON reviews(merchant_id, created_at DESC);
CREATE TABLE favourites (
  customer_id uuid NOT NULL REFERENCES customers(id),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (customer_id, merchant_id)
);

-- Payment methods used by loyalty/gift cards (tenders that are not money movements through a PSP)
ALTER TABLE payments DROP CONSTRAINT payments_method_check;
ALTER TABLE payments ADD CONSTRAINT payments_method_check CHECK (method IN ('cash','card','duitnow_qr','ewallet','fpx','other','points','voucher','gift_card'));
ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_entry_type_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_entry_type_check CHECK (entry_type IN ('payment','refund','discount','fee','cash_in','cash_out'));

-- RLS on every table above that carries merchant_id (merchant_profiles/booking_settings included).
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['merchant_profiles','table_sessions','split_shares','booking_settings','reservations','waitlist_entries',
    'loyalty_programs','loyalty_accounts','loyalty_ledger','vouchers','voucher_redemptions','conversations','messages',
    'consents','notifications','campaigns','reviews','favourites'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant())', t);
  END LOOP;
END $$;
-- +goose StatementEnd

-- Customer-private tables: merchants never read them directly.
REVOKE ALL ON consents, push_tokens, favourites FROM restaurant_app;
-- Tenants must not be able to rewrite what customers consented to or see raw notification queue contents of others.
REVOKE UPDATE, DELETE ON consents FROM restaurant_platform;
REVOKE UPDATE, DELETE ON loyalty_ledger FROM restaurant_app, restaurant_platform;

-- +goose Down
DROP TABLE favourites, reviews, campaigns, notifications, push_tokens, consents, messages, conversations, voucher_redemptions, vouchers,
  loyalty_ledger, loyalty_accounts, loyalty_programs, waitlist_entries, reservations, booking_settings, split_shares, table_sessions, merchant_profiles CASCADE;
ALTER TABLE customers DROP COLUMN birthday;
ALTER TABLE menu_items DROP COLUMN dietary;
ALTER TABLE branches DROP COLUMN lat, DROP COLUMN lng;
