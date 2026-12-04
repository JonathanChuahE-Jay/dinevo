import type { Allergens } from "./types";

export interface AllergenText {
  /** Main line shown on every item. */
  primary: string;
  /** Optional cross-contact line. */
  secondary?: string;
  tone: "declared" | "none" | "unknown";
}

const clean = (xs: string[] | undefined) => (xs ?? []).map((x) => x.trim()).filter(Boolean);

/**
 * Text for the allergen line of an item. An item is NEVER described as safe
 * unless the restaurant explicitly declared "no allergens" (and even then we
 * only say "No declared allergens").
 */
export function allergenText(a: Allergens | undefined | null): AllergenText {
  if (!a || a.status === "unknown") return { primary: "Allergens: not confirmed \u2014 ask staff", tone: "unknown" };
  if (a.status === "declared") {
    const contains = clean(a.allergens);
    const cross = clean(a.cross_contact);
    if (contains.length === 0 && cross.length === 0) return { primary: "Allergens: not confirmed \u2014 ask staff", tone: "unknown" };
    return {
      primary: contains.length ? `Contains: ${contains.join(", ")}` : "No declared allergens",
      secondary: cross.length ? `May contain: ${cross.join(", ")}` : undefined,
      tone: "declared",
    };
  }
  if (a.status === "not_declared") {
    const cross = clean(a.cross_contact);
    return { primary: "No declared allergens", secondary: cross.length ? `May contain: ${cross.join(", ")}` : undefined, tone: "none" };
  }
  return { primary: "Allergens: not confirmed \u2014 ask staff", tone: "unknown" };
}

export const ALLERGEN_DISCLAIMER = "Allergen information is provided by the restaurant. Always tell staff about allergies.";
