export interface ApiErrorBody { code: string; message: string; details?: Record<string, unknown> }

export interface Tokens { access_token: string; refresh_token: string; expires_at: string }
export interface Membership { id: string; merchant_id: string; merchant_name: string; branch_id?: string; role: string }
export interface UserInfo { id: string; name: string; email: string; platform_admin: boolean }
export interface LoginResult { tokens: Tokens; user: UserInfo; memberships: Membership[]; active?: Membership }
export interface Me {
  user: UserInfo; memberships: Membership[]; active_membership_id: string | null;
  role: string; branch_id: string | null; permissions: string[]; merchant_id: string;
}

export interface Branch {
  id: string; name: string; address: string; timezone: string; currency: string;
  opening_hours: Record<string, unknown>; tax_rate_bps: number; service_charge_bps: number;
  tax_inclusive: boolean; tax_label: string; rounding_enabled: boolean; active: boolean;
}
export interface Category { id: string; name: string; sort: number; active: boolean }
export interface Variant { id: string; name: string; price_delta_cents: number; active: boolean }
export interface Modifier { id: string; name: string; price_delta_cents: number; active: boolean }
export interface ModifierGroup { id: string; name: string; min_select: number; max_select: number; modifiers: Modifier[] }
export type AllergenStatus = "unknown" | "declared" | "not_declared";
export interface Allergens { status: AllergenStatus; allergens: string[]; cross_contact: string[]; ingredients_text: string; verified_by?: string }
export interface MenuItem {
  id: string; category_id: string | null; name: string; description: string; base_price_cents: number;
  station_id: string | null; image_url: string; active: boolean; allergens: Allergens;
  variants: Variant[]; modifier_groups: ModifierGroup[]; price_cents?: number; available?: boolean;
}
export interface BranchMenu { categories: Category[]; items: MenuItem[]; version: string }
export interface Table { id: string; name: string; area: string; seats: number; pos_x: number; pos_y: number; active: boolean }
export interface Station { id: string; name: string; active: boolean }

export type OrderStatus = "draft" | "placed" | "accepted" | "preparing" | "ready" | "served" | "completed" | "cancelled" | "void";
export type OrderType = "dine_in" | "takeaway" | "pickup";
export interface OrderLine {
  id: string; item_id: string; variant_id?: string; name: string; variant_name: string;
  modifiers: { id: string; name: string; price_delta_cents: number }[];
  unit_price_cents: number; qty: number; line_total_cents: number; note: string; station_id?: string;
  status: "pending" | "preparing" | "ready" | "served" | "cancelled";
}
export interface Order {
  id: string; branch_id: string; order_no?: number; business_day: string; local_ref?: string; type: OrderType;
  table_id?: string; table_name?: string; status: OrderStatus; currency: string;
  subtotal_cents: number; discount_cents: number; service_charge_cents: number; tax_cents: number;
  rounding_cents: number; total_cents: number; paid_cents: number; refunded_cents: number; balance_cents: number;
  tax_rate_bps: number; service_charge_bps: number; tax_inclusive: boolean;
  discount_percent_bps: number; discount_fixed_cents: number; discount_note: string;
  customer_name: string; note: string; needs_review: boolean; version: number; created_at: string;
  lines: OrderLine[]; payments?: Payment[];
}
export interface Payment {
  id: string; order_id: string; method: string; provider: string; amount_cents: number;
  tendered_cents?: number; change_cents: number; refunded_cents: number; status: string; failure_reason?: string;
}
export interface LineInput {
  id: string; item_id: string; variant_id?: string; modifier_ids?: string[]; qty: number; note?: string;
  expected_unit_price_cents?: number;
}
export interface CreateOrderInput {
  id: string; branch_id: string; type: OrderType; table_id?: string; lines: LineInput[]; note?: string;
  customer_name?: string; local_ref?: string; client_created_at?: string; place?: boolean;
}
export interface Shift {
  id: string; branch_id: string; opened_at: string; opening_float_cents: number; status: "open" | "closed";
  closed_at?: string; expected_cash_cents?: number; counted_cash_cents?: number; variance_cents?: number; note: string;
}
export interface ShiftSummary {
  shift: Shift; orders_count: number; sales_cents: number; refunds_cents: number; net_cents: number;
  by_method: Record<string, number>; cash_sales_cents: number; cash_refunds_cents: number; expected_cash_cents: number;
}
export interface Ticket {
  order_id: string; order_no?: number; local_ref?: string; type: OrderType; table?: string; status: OrderStatus;
  note: string; placed_at: string; age_seconds: number;
  lines: { id: string; name: string; variant_name: string; modifiers: { name: string }[]; qty: number; note: string; station_id?: string; status: string; fired_at?: string }[];
}
export interface Staff {
  membership_id: string; user_id: string; name: string; email: string; role: string; branch_id?: string;
  staff_code?: string; has_pin: boolean; active: boolean;
}
export interface SalesRow {
  day: string; orders: number; subtotal_cents: number; discount_cents: number; service_charge_cents: number;
  tax_cents: number; rounding_cents: number; total_cents: number; paid_cents: number; refunded_cents: number; net_cents: number;
}
export interface Ingredient { id: string; name: string; unit: string; cost_per_unit_cents: number; reorder_level: number }
export interface StockRow { ingredient_id: string; name: string; unit: string; qty: number; reorder_level: number; low: boolean }
export interface AuditEntry { id: number; action: string; entity_type: string; entity_id: string; created_at: string; actor_user_id?: string; meta?: unknown }
export interface AdminMerchant { id: string; name: string; slug: string; status: string; plan_code: string; branches: number; created_at: string }

export type SyncOp = { id: string; type: "order.create" | "order.add_lines" | "order.place" | "order.status" | "payment.take" | "payment.refund"; payload: unknown };
export interface SyncResult { id: string; status: "ok" | "error"; code?: string; message?: string; retry?: boolean; needs_review?: boolean }
