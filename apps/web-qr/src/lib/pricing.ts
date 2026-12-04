import type { MenuItem, ModifierGroup } from "./types";

export const NOTE_MAX = 120;
export const QTY_MAX = 99;

export const activeVariants = (item: MenuItem) => (item.variants ?? []).filter((v) => v.active);

/** Groups with at least one active modifier. */
export function activeGroups(item: MenuItem): ModifierGroup[] {
  return (item.modifier_groups ?? [])
    .map((g) => ({ ...g, modifiers: (g.modifiers ?? []).filter((m) => m.active) }))
    .filter((g) => g.modifiers.length > 0);
}

/** Effective [min, max] selection count of a group given its active modifiers. */
export function groupBounds(g: ModifierGroup): { min: number; max: number } {
  const n = g.modifiers.length;
  const max = g.max_select > 0 ? Math.min(g.max_select, n) : n;
  const min = Math.min(Math.max(g.min_select, 0), max);
  return { min, max };
}

/** Unit price preview (display only - the server prices everything). */
export function previewUnitPrice(item: MenuItem, variantId: string | null, modifierIds: string[]): number {
  let p = item.price_cents;
  if (variantId) p += item.variants?.find((v) => v.id === variantId)?.price_delta_cents ?? 0;
  const ids = new Set(modifierIds);
  for (const g of item.modifier_groups ?? []) for (const m of g.modifiers ?? []) if (ids.has(m.id)) p += m.price_delta_cents;
  return p;
}

export function previewLineTotal(item: MenuItem, variantId: string | null, modifierIds: string[], qty: number): number {
  return previewUnitPrice(item, variantId, modifierIds) * Math.max(0, qty);
}

/** First validation problem with the current selection, or null when it can be added. */
export function validateSelection(item: MenuItem, variantId: string | null, selected: Record<string, string[]>): string | null {
  const variants = activeVariants(item);
  if (variants.length > 0 && !(variantId && variants.some((v) => v.id === variantId))) return "Please choose an option.";
  for (const g of activeGroups(item)) {
    const n = (selected[g.id] ?? []).length;
    const { min, max } = groupBounds(g);
    if (n < min) return min === 1 ? `Please choose an option for ${g.name}.` : `Please choose at least ${min} for ${g.name}.`;
    if (n > max) return `Choose at most ${max} for ${g.name}.`;
  }
  return null;
}

/** Short hint under a modifier group title. */
export function groupHint(g: ModifierGroup): string {
  const { min, max } = groupBounds(g);
  if (max === 1) return min >= 1 ? "Choose 1 (required)" : "Choose 1 (optional)";
  if (min >= 1) return min === max ? `Choose ${min} (required)` : `Choose ${min} to ${max} (required)`;
  return `Choose up to ${max} (optional)`;
}

export function signedMoney(cents: number, fmt: (c: number) => string): string {
  return cents === 0 ? "" : cents > 0 ? `+${fmt(cents)}` : fmt(cents);
}
