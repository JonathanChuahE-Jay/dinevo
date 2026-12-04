-- +goose Up
ALTER TABLE customers ADD COLUMN referral_code text NOT NULL DEFAULT substr(replace(gen_random_uuid()::text, '-', ''), 1, 8);
CREATE UNIQUE INDEX customers_referral_uq ON customers(referral_code);
ALTER TABLE loyalty_programs ADD COLUMN referral_bonus_points int NOT NULL DEFAULT 0 CHECK (referral_bonus_points >= 0);
CREATE TABLE referrals (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  referrer_id uuid NOT NULL REFERENCES customers(id),
  referred_id uuid NOT NULL REFERENCES customers(id),
  rewarded boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (merchant_id, referred_id),
  CHECK (referrer_id <> referred_id)
);
ALTER TABLE referrals ENABLE ROW LEVEL SECURITY;
ALTER TABLE referrals FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON referrals USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant());

ALTER TABLE ledger_entries DROP CONSTRAINT ledger_entries_entry_type_check;
ALTER TABLE ledger_entries ADD CONSTRAINT ledger_entries_entry_type_check
  CHECK (entry_type IN ('payment','refund','discount','fee','cash_in','cash_out','deposit','deposit_refund','gift_card_sale','subscription_sale','commission'));
ALTER TABLE reservations ADD COLUMN deposit_status text NOT NULL DEFAULT 'none' CHECK (deposit_status IN ('none','held','refunded','forfeited'));
ALTER TABLE reservations ADD COLUMN deposit_expires_at timestamptz;

-- Sponsored listings (Phase 3 marketplace revenue; referenced by discovery ordering).
CREATE TABLE sponsored_listings (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  starts_at timestamptz NOT NULL,
  ends_at timestamptz NOT NULL,
  budget_cents bigint NOT NULL CHECK (budget_cents > 0),
  spent_cents bigint NOT NULL DEFAULT 0 CHECK (spent_cents >= 0),
  cpc_cents int NOT NULL DEFAULT 50,
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (ends_at > starts_at)
);
ALTER TABLE sponsored_listings ENABLE ROW LEVEL SECURITY;
ALTER TABLE sponsored_listings FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON sponsored_listings USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant());

-- +goose Down
DROP TABLE sponsored_listings;
ALTER TABLE reservations DROP COLUMN deposit_status, DROP COLUMN deposit_expires_at;
DROP TABLE referrals;
ALTER TABLE loyalty_programs DROP COLUMN referral_bonus_points;
ALTER TABLE customers DROP COLUMN referral_code;
