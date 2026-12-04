import type { MenuItem, LineInput, Branch } from "./types";

/**
 * Client-side pricing used by the POS for instant totals and for offline sales.
 * It MIRRORS apps/api/internal/order/pricing.go; the server is authoritative and
 * re-prices every order, so a drift here can only cause a "needs review" flag,
 * never a wrong charge. Shared test vectors keep both implementations in step.
 */
export interface Totals { subtotal: number; discount: number; service: number; tax: number; rounding: number; total: number }
export interface PriceConfig { taxRateBps: number; serviceChargeBps: number; taxInclusive: boolean; rounding: boolean }
export interface DiscountSpec { fixedCents?: number; percentBps?: number }

const mulDivRound = (a: number, b: number, d: number) => (d === 0 ? 0 : Math.floor((a * b + Math.floor(d / 2)) / d));

export function round5(c: number): number {
  if (c < 0) return -round5(-c);
  return Math.floor((c + 2) / 5) * 5;
}

export function priceOrder(subtotal: number, d: DiscountSpec, c: PriceConfig): Totals {
  subtotal = Math.max(0, subtotal);
  let discount = d.percentBps ? mulDivRound(subtotal, d.percentBps, 10000) : d.fixedCents ?? 0;
  discount = Math.min(Math.max(0, discount), subtotal);
  const net = subtotal - discount;
  const service = mulDivRound(net, c.serviceChargeBps, 10000);
  const gross = net + service;
  let tax: number, total: number;
  if (c.taxInclusive) { tax = gross - mulDivRound(gross, 10000, 10000 + c.taxRateBps); total = gross; }
  else { tax = mulDivRound(gross, c.taxRateBps, 10000); total = gross + tax; }
  let rounding = 0;
  if (c.rounding) { const r = round5(total); rounding = r - total; total = r; }
  return { subtotal, discount, service, tax, rounding, total };
}

export function configFromBranch(b: Pick<Branch, "tax_rate_bps" | "service_charge_bps" | "tax_inclusive" | "rounding_enabled">): PriceConfig {
  return { taxRateBps: b.tax_rate_bps, serviceChargeBps: b.service_charge_bps, taxInclusive: b.tax_inclusive, rounding: b.rounding_enabled };
}

/** A line as chosen in the POS (before it becomes a LineInput). */
export interface CartLine {
  id: string; item: MenuItem; variantId?: string; modifierIds: string[]; qty: number; note: string;
}

export function unitPrice(l: CartLine): number {
  let p = l.item.price_cents ?? l.item.base_price_cents;
  const v = l.item.variants.find((x) => x.id === l.variantId);
  if (v) p += v.price_delta_cents;
  for (const g of l.item.modifier_groups) for (const m of g.modifiers) if (l.modifierIds.includes(m.id)) p += m.price_delta_cents;
  return Math.max(0, p);
}

export const lineTotal = (l: CartLine) => unitPrice(l) * l.qty;

export function toLineInput(l: CartLine): LineInput {
  return {
    id: l.id, item_id: l.item.id, variant_id: l.variantId, modifier_ids: l.modifierIds.length ? l.modifierIds : undefined,
    qty: l.qty, note: l.note || undefined, expected_unit_price_cents: unitPrice(l),
  };
}

/** Returns an error message if the selection violates the item's variant/modifier rules. */
export function validateSelection(item: MenuItem, variantId: string | undefined, modifierIds: string[]): string | null {
  if (item.variants.some((v) => v.active) && !variantId) return "Choose a size/variant";
  for (const g of item.modifier_groups) {
    const n = g.modifiers.filter((m) => modifierIds.includes(m.id)).length;
    if (n < g.min_select) return `${g.name}: choose at least ${g.min_select}`;
    if (n > g.max_select) return `${g.name}: choose at most ${g.max_select}`;
  }
  return null;
}
