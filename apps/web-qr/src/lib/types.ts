export type AllergenStatus = "unknown" | "declared" | "not_declared";

export interface Allergens {
  status: AllergenStatus;
  allergens: string[];
  cross_contact: string[];
}

export interface Variant { id: string; name: string; price_delta_cents: number; active: boolean }
export interface Modifier { id: string; name: string; price_delta_cents: number; active: boolean }
export interface ModifierGroup { id: string; name: string; min_select: number; max_select: number; modifiers: Modifier[] }
export interface Category { id: string; name: string; sort: number }

export interface MenuItem {
  id: string;
  category_id: string;
  name: string;
  description?: string;
  base_price_cents: number;
  price_cents: number;
  available: boolean;
  allergens: Allergens;
  variants: Variant[];
  modifier_groups: ModifierGroup[];
}

export interface QrInfo {
  session_secret: string;
  restaurant: string;
  branch: string;
  table: string;
  currency: string;
  tax_label: string;
  accepting_orders: boolean;
  menu: { categories: Category[]; items: MenuItem[]; version: number | string };
}

export type OrderStatus = "draft" | "placed" | "accepted" | "preparing" | "ready" | "served" | "completed" | "cancelled" | "void";

export interface GuestLine {
  id: string;
  name: string;
  variant_name: string;
  modifiers: { name: string; price_delta_cents: number }[];
  unit_price_cents: number;
  qty: number;
  line_total_cents: number;
  note: string;
  status: string;
}

export interface Split { id: string; label: string; amount_cents: number; paid: boolean }

export interface GuestOrder {
  id: string;
  status: OrderStatus;
  order_no?: string | number;
  lines: GuestLine[];
  subtotal_cents: number;
  service_charge_cents: number;
  tax_cents: number;
  rounding_cents: number;
  discount_cents: number;
  total_cents: number;
  paid_cents: number;
  balance_cents: number;
  splits: Split[];
}

export interface SessionState { status: "open" | "closed"; order: GuestOrder | null }

export type PayMethod = "card" | "duitnow_qr" | "ewallet" | "fpx";

export interface PayResult { payment_status: "captured" | "failed"; failure?: string; order: GuestOrder }

export interface NewLine { id: string; item_id: string; variant_id?: string; modifier_ids?: string[]; qty: number; note?: string }

export type SplitRequest = { mode: "equal"; ways: number } | { mode: "custom"; amounts_cents: number[]; labels?: string[] };
