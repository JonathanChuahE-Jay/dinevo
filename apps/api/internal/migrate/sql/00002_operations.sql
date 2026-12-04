-- +goose Up
-- Phase 1: menu, floor, orders, payments/ledger, shifts, inventory.

-- Stations & tables -----------------------------------------------------------
CREATE TABLE stations (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  name text NOT NULL,
  active boolean NOT NULL DEFAULT true,
  UNIQUE (branch_id, name)
);

CREATE TABLE dining_tables (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  name text NOT NULL,
  area text NOT NULL DEFAULT 'Main',
  seats int NOT NULL DEFAULT 2 CHECK (seats > 0),
  pos_x int NOT NULL DEFAULT 0,
  pos_y int NOT NULL DEFAULT 0,
  active boolean NOT NULL DEFAULT true,
  UNIQUE (branch_id, name)
);

-- Menu ------------------------------------------------------------------------
CREATE TABLE menu_categories (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  sort int NOT NULL DEFAULT 0,
  active boolean NOT NULL DEFAULT true
);

CREATE TABLE menu_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  category_id uuid REFERENCES menu_categories(id),
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  base_price_cents bigint NOT NULL CHECK (base_price_cents >= 0),
  station_id uuid REFERENCES stations(id),
  image_url text NOT NULL DEFAULT '',
  active boolean NOT NULL DEFAULT true,
  -- Allergy safety: 'unknown' is the default and is never treated as "safe".
  allergen_status text NOT NULL DEFAULT 'unknown' CHECK (allergen_status IN ('unknown','declared','not_declared')),
  allergens text[] NOT NULL DEFAULT '{}',
  cross_contact text[] NOT NULL DEFAULT '{}',
  ingredients_text text NOT NULL DEFAULT '',
  allergen_verified_by uuid,
  allergen_verified_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT allergens_only_when_declared CHECK
    (allergen_status = 'declared' OR (cardinality(allergens) = 0 AND cardinality(cross_contact) = 0)),
  CONSTRAINT declared_requires_verifier CHECK
    (allergen_status = 'unknown' OR (allergen_verified_by IS NOT NULL AND allergen_verified_at IS NOT NULL))
);
CREATE INDEX menu_items_category ON menu_items(merchant_id, category_id);

CREATE TABLE menu_variants (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  item_id uuid NOT NULL REFERENCES menu_items(id) ON DELETE CASCADE,
  name text NOT NULL,
  price_delta_cents bigint NOT NULL DEFAULT 0,
  sort int NOT NULL DEFAULT 0,
  active boolean NOT NULL DEFAULT true
);

CREATE TABLE modifier_groups (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  min_select int NOT NULL DEFAULT 0 CHECK (min_select >= 0),
  max_select int NOT NULL DEFAULT 1 CHECK (max_select >= 1),
  CHECK (max_select >= min_select)
);

CREATE TABLE modifiers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  group_id uuid NOT NULL REFERENCES modifier_groups(id) ON DELETE CASCADE,
  name text NOT NULL,
  price_delta_cents bigint NOT NULL DEFAULT 0,
  active boolean NOT NULL DEFAULT true
);

CREATE TABLE item_modifier_groups (
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  item_id uuid NOT NULL REFERENCES menu_items(id) ON DELETE CASCADE,
  group_id uuid NOT NULL REFERENCES modifier_groups(id) ON DELETE CASCADE,
  PRIMARY KEY (item_id, group_id)
);

-- Per-branch availability and price override (no row = available at base price).
CREATE TABLE branch_items (
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  item_id uuid NOT NULL REFERENCES menu_items(id) ON DELETE CASCADE,
  price_cents bigint CHECK (price_cents >= 0),
  available boolean NOT NULL DEFAULT true,
  PRIMARY KEY (branch_id, item_id)
);

-- Shifts ----------------------------------------------------------------------
CREATE TABLE shifts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  opened_by uuid NOT NULL REFERENCES memberships(id),
  opened_at timestamptz NOT NULL DEFAULT now(),
  opening_float_cents bigint NOT NULL DEFAULT 0 CHECK (opening_float_cents >= 0),
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
  closed_by uuid REFERENCES memberships(id),
  closed_at timestamptz,
  expected_cash_cents bigint,
  counted_cash_cents bigint,
  variance_cents bigint,
  note text NOT NULL DEFAULT ''
);
-- one open shift per cashier per branch
CREATE UNIQUE INDEX shifts_one_open ON shifts(branch_id, opened_by) WHERE status = 'open';

-- Orders ----------------------------------------------------------------------
CREATE TABLE order_counters (
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  day date NOT NULL,
  last_no int NOT NULL DEFAULT 0,
  PRIMARY KEY (branch_id, day)
);

CREATE TABLE orders (
  id uuid PRIMARY KEY,                       -- client generated (idempotent create)
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  order_no int,                              -- server issued, per branch per day
  business_day date NOT NULL,
  local_ref text NOT NULL DEFAULT '',        -- optimistic number issued while offline
  type text NOT NULL CHECK (type IN ('dine_in','takeaway','pickup','delivery','qr')),
  table_id uuid REFERENCES dining_tables(id),
  status text NOT NULL DEFAULT 'draft' CHECK (status IN
    ('draft','placed','accepted','preparing','ready','served','completed','cancelled','void')),
  currency text NOT NULL DEFAULT 'MYR',
  subtotal_cents bigint NOT NULL DEFAULT 0,
  discount_cents bigint NOT NULL DEFAULT 0,
  service_charge_cents bigint NOT NULL DEFAULT 0,
  tax_cents bigint NOT NULL DEFAULT 0,
  rounding_cents bigint NOT NULL DEFAULT 0,
  total_cents bigint NOT NULL DEFAULT 0,
  paid_cents bigint NOT NULL DEFAULT 0,
  refunded_cents bigint NOT NULL DEFAULT 0,
  tax_rate_bps int NOT NULL DEFAULT 0,
  service_charge_bps int NOT NULL DEFAULT 0,
  tax_inclusive boolean NOT NULL DEFAULT false,
  discount_percent_bps int NOT NULL DEFAULT 0 CHECK (discount_percent_bps BETWEEN 0 AND 10000),
  discount_fixed_cents bigint NOT NULL DEFAULT 0 CHECK (discount_fixed_cents >= 0),
  rounding_enabled boolean NOT NULL DEFAULT true,
  discount_note text NOT NULL DEFAULT '',
  customer_name text NOT NULL DEFAULT '',
  note text NOT NULL DEFAULT '',
  shift_id uuid REFERENCES shifts(id),
  created_by uuid REFERENCES memberships(id),
  version int NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  client_created_at timestamptz,
  placed_at timestamptz,
  completed_at timestamptz,
  cancel_reason text NOT NULL DEFAULT '',
  needs_review boolean NOT NULL DEFAULT false,   -- offline sync conflict (price/availability/payment mismatch)
  CHECK (paid_cents >= 0 AND refunded_cents >= 0 AND refunded_cents <= paid_cents)
);
CREATE INDEX orders_branch_status ON orders(merchant_id, branch_id, status);
CREATE INDEX orders_branch_day ON orders(branch_id, business_day);
CREATE UNIQUE INDEX orders_no_uq ON orders(branch_id, business_day, order_no) WHERE order_no IS NOT NULL;

CREATE TABLE order_lines (
  id uuid PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  order_id uuid NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
  item_id uuid NOT NULL REFERENCES menu_items(id),
  variant_id uuid REFERENCES menu_variants(id),
  name text NOT NULL,                        -- snapshots: menu edits never change history
  variant_name text NOT NULL DEFAULT '',
  modifiers jsonb NOT NULL DEFAULT '[]',
  unit_price_cents bigint NOT NULL CHECK (unit_price_cents >= 0),
  qty int NOT NULL CHECK (qty > 0),
  line_total_cents bigint NOT NULL,
  note text NOT NULL DEFAULT '',
  station_id uuid REFERENCES stations(id),
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','preparing','ready','served','cancelled')),
  fired_at timestamptz,
  ready_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX order_lines_order ON order_lines(order_id);
CREATE INDEX order_lines_station_status ON order_lines(station_id, status);

CREATE TABLE order_events (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  order_id uuid NOT NULL REFERENCES orders(id),
  type text NOT NULL,
  from_status text,
  to_status text,
  actor uuid,
  data jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX order_events_order ON order_events(order_id);
CREATE TRIGGER order_events_append_only BEFORE UPDATE OR DELETE ON order_events
  FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- Payments & ledger -------------------------------------------------------------
CREATE TABLE payments (
  id uuid PRIMARY KEY,                       -- client generated
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  order_id uuid NOT NULL REFERENCES orders(id),
  shift_id uuid REFERENCES shifts(id),
  method text NOT NULL CHECK (method IN ('cash','card','duitnow_qr','ewallet','fpx','other')),
  provider text NOT NULL DEFAULT 'manual',
  provider_ref text NOT NULL DEFAULT '',
  amount_cents bigint NOT NULL CHECK (amount_cents > 0),
  tendered_cents bigint,
  change_cents bigint NOT NULL DEFAULT 0,
  refunded_cents bigint NOT NULL DEFAULT 0 CHECK (refunded_cents >= 0),
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','captured','failed','cancelled')),
  failure_reason text NOT NULL DEFAULT '',
  created_by uuid REFERENCES memberships(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  captured_at timestamptz,
  CHECK (refunded_cents <= amount_cents)
);
CREATE INDEX payments_order ON payments(order_id);
CREATE INDEX payments_shift ON payments(shift_id);

CREATE TABLE refunds (
  id uuid PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  payment_id uuid NOT NULL REFERENCES payments(id),
  order_id uuid NOT NULL REFERENCES orders(id),
  shift_id uuid REFERENCES shifts(id),
  amount_cents bigint NOT NULL CHECK (amount_cents > 0),
  reason text NOT NULL,
  status text NOT NULL DEFAULT 'completed' CHECK (status IN ('completed','failed')),
  provider_ref text NOT NULL DEFAULT '',
  created_by uuid REFERENCES memberships(id),
  created_at timestamptz NOT NULL DEFAULT now()
);

-- Append-only financial record. Signed amounts: money in is positive.
CREATE TABLE ledger_entries (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  shift_id uuid,
  order_id uuid,
  payment_id uuid,
  refund_id uuid,
  entry_type text NOT NULL CHECK (entry_type IN ('payment','refund','discount','fee','cash_in','cash_out')),
  method text NOT NULL DEFAULT '',
  amount_cents bigint NOT NULL,
  currency text NOT NULL DEFAULT 'MYR',
  memo text NOT NULL DEFAULT '',
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ledger_branch_time ON ledger_entries(merchant_id, branch_id, created_at);
CREATE INDEX ledger_shift ON ledger_entries(shift_id);
-- A payment/refund can only be booked once.
CREATE UNIQUE INDEX ledger_payment_once ON ledger_entries(payment_id) WHERE entry_type = 'payment';
CREATE UNIQUE INDEX ledger_refund_once ON ledger_entries(refund_id) WHERE entry_type = 'refund';
CREATE TRIGGER ledger_append_only BEFORE UPDATE OR DELETE ON ledger_entries
  FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- Inventory ---------------------------------------------------------------------
CREATE TABLE ingredients (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  name text NOT NULL,
  unit text NOT NULL DEFAULT 'g',
  cost_per_unit_cents numeric(14,4) NOT NULL DEFAULT 0,
  reorder_level numeric(14,3) NOT NULL DEFAULT 0,
  active boolean NOT NULL DEFAULT true,
  UNIQUE (merchant_id, name)
);

CREATE TABLE recipes (
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  item_id uuid NOT NULL REFERENCES menu_items(id) ON DELETE CASCADE,
  ingredient_id uuid NOT NULL REFERENCES ingredients(id),
  qty numeric(14,4) NOT NULL CHECK (qty > 0),
  PRIMARY KEY (item_id, ingredient_id)
);

CREATE TABLE stock_levels (
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  ingredient_id uuid NOT NULL REFERENCES ingredients(id),
  qty numeric(14,3) NOT NULL DEFAULT 0,
  PRIMARY KEY (branch_id, ingredient_id)
);

CREATE TABLE stock_movements (
  id bigserial PRIMARY KEY,
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  ingredient_id uuid NOT NULL REFERENCES ingredients(id),
  movement_type text NOT NULL CHECK (movement_type IN ('purchase','sale','sale_reversal','adjustment','wastage')),
  qty_delta numeric(14,3) NOT NULL,
  order_line_id uuid,
  note text NOT NULL DEFAULT '',
  created_by uuid,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX stock_movements_ing ON stock_movements(branch_id, ingredient_id, created_at);
-- Deduction and its reversal can each happen once per (line, ingredient).
CREATE UNIQUE INDEX stock_sale_once ON stock_movements(order_line_id, ingredient_id, movement_type)
  WHERE movement_type IN ('sale','sale_reversal');
CREATE TRIGGER stock_movements_append_only BEFORE UPDATE OR DELETE ON stock_movements
  FOR EACH ROW EXECUTE FUNCTION forbid_mutation();

-- Print jobs (receipt bridge pulls these) ------------------------------------------
CREATE TABLE printers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  name text NOT NULL,
  kind text NOT NULL DEFAULT 'receipt' CHECK (kind IN ('receipt','kitchen')),
  host text NOT NULL DEFAULT '',
  port int NOT NULL DEFAULT 9100,
  paper_width int NOT NULL DEFAULT 48,
  active boolean NOT NULL DEFAULT true
);

CREATE TABLE print_jobs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  merchant_id uuid NOT NULL REFERENCES merchants(id),
  branch_id uuid NOT NULL REFERENCES branches(id),
  printer_id uuid REFERENCES printers(id),
  kind text NOT NULL DEFAULT 'receipt',
  order_id uuid REFERENCES orders(id),
  payload bytea NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','printed','failed')),
  attempts int NOT NULL DEFAULT 0,
  last_error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  printed_at timestamptz
);
CREATE INDEX print_jobs_pending ON print_jobs(branch_id, created_at) WHERE status = 'pending';

-- RLS for every new tenant table ---------------------------------------------------
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['stations','dining_tables','menu_categories','menu_items','menu_variants',
    'modifier_groups','modifiers','item_modifier_groups','branch_items','shifts','order_counters','orders',
    'order_lines','order_events','payments','refunds','ledger_entries','ingredients','recipes',
    'stock_levels','stock_movements','printers','print_jobs'] LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (merchant_id = app_merchant()) WITH CHECK (merchant_id = app_merchant())', t);
  END LOOP;
END $$;
-- +goose StatementEnd

-- KDS change notifications fan out via LISTEN/NOTIFY (see kds.Hub).

-- +goose Down
DROP TABLE print_jobs, printers, stock_movements, stock_levels, recipes, ingredients, ledger_entries, refunds, payments,
  order_events, order_lines, orders, order_counters, shifts, branch_items, item_modifier_groups, modifiers,
  modifier_groups, menu_variants, menu_items, menu_categories, dining_tables, stations CASCADE;
