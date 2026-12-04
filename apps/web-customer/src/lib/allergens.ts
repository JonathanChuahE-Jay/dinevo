/** Allergen / diet vocabulary and the ONLY place that decides how a verdict is worded and coloured. */

export const ALLERGENS = [
  { code: "peanuts", label: "Peanuts" },
  { code: "tree_nuts", label: "Tree nuts" },
  { code: "milk", label: "Milk" },
  { code: "egg", label: "Egg" },
  { code: "soy", label: "Soy" },
  { code: "wheat_gluten", label: "Wheat / gluten" },
  { code: "fish", label: "Fish" },
  { code: "crustaceans", label: "Crustaceans" },
  { code: "molluscs", label: "Molluscs" },
  { code: "sesame", label: "Sesame" },
  { code: "sulphites", label: "Sulphites" },
  { code: "celery", label: "Celery" },
  { code: "mustard", label: "Mustard" },
  { code: "lupin", label: "Lupin" },
] as const;

export type AllergenCode = (typeof ALLERGENS)[number]["code"];
export const ALLERGEN_CODES: string[] = ALLERGENS.map((a) => a.code);

export const DIET_TAGS = [
  { code: "vegetarian", label: "Vegetarian" },
  { code: "vegan", label: "Vegan" },
  { code: "halal", label: "Halal" },
] as const;
export type DietCode = (typeof DIET_TAGS)[number]["code"];
export const DIET_CODES: string[] = DIET_TAGS.map((d) => d.code);

export function allergenLabel(code: string): string {
  return ALLERGENS.find((a) => a.code === code)?.label ?? code.replace(/_/g, " ");
}

export type Verdict = "no_declared_allergen" | "contains" | "may_contain" | "unknown";
export type Tone = "green" | "orange" | "red" | "amber";

export interface VerdictView {
  verdict: Verdict;
  tone: Tone;
  label: string;
  icon: string;
  /** Higher = more attention needed. */
  severity: number;
}

const KNOWN: Verdict[] = ["no_declared_allergen", "contains", "may_contain", "unknown"];

/** Anything we do not recognise is treated as UNKNOWN (never as safe). */
export function normalizeVerdict(v: unknown): Verdict {
  return typeof v === "string" && (KNOWN as string[]).includes(v) ? (v as Verdict) : "unknown";
}

export function verdictView(v: unknown, matched: string[] = []): VerdictView {
  const verdict = normalizeVerdict(v);
  const list = matched.map(allergenLabel).join(", ");
  switch (verdict) {
    case "contains":
      return { verdict, tone: "red", icon: "shield-alert", severity: 3, label: list ? `Contains ${list}` : "Contains one of your allergens" };
    case "may_contain":
      return { verdict, tone: "orange", icon: "alert-triangle", severity: 2, label: list ? `May contain ${list} (cross-contact)` : "May contain traces of your allergens" };
    case "no_declared_allergen":
      return { verdict, tone: "green", icon: "check", severity: 0, label: "Restaurant declares none of your allergens — always tell staff" };
    default:
      return { verdict: "unknown", tone: "amber", icon: "circle-help", severity: 1, label: "Not confirmed by restaurant — ask staff" };
  }
}

/** True for verdicts that mean "do not pick this dish without talking to staff". */
export function isBlocking(v: unknown): boolean {
  const n = normalizeVerdict(v);
  return n === "contains" || n === "may_contain";
}

export interface DishAllergenData {
  allergen_status?: string;
  allergens?: string[];
  cross_contact?: string[];
}

/** Mirror of the server rule for rows that only carry raw declarations (dish search). */
export function clientVerdict(d: DishAllergenData, avoid: string[]): { verdict: Verdict; matched: string[] } | null {
  if (avoid.length === 0) return null; // nothing to check -> show no verdict at all
  if (d.allergen_status !== "declared" && d.allergen_status !== "not_declared") return { verdict: "unknown", matched: [] };
  const contains = avoid.filter((a) => d.allergens?.includes(a)).sort();
  if (contains.length) return { verdict: "contains", matched: contains };
  const maybe = avoid.filter((a) => d.cross_contact?.includes(a)).sort();
  if (maybe.length) return { verdict: "may_contain", matched: maybe };
  return { verdict: "no_declared_allergen", matched: [] };
}

export const FALLBACK_DISCLAIMER =
  "Allergen information comes from the restaurant. “Not confirmed” means the restaurant has not confirmed it. Always tell staff about your allergies.";
