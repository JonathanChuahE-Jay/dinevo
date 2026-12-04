/** Menu-engineering and insights helpers. */
export type MenuClass = "star" | "workhorse" | "puzzle" | "dog" | "needs_recipe";
export const CLASS_INFO: Record<MenuClass, { label: string; kind: "ok" | "warn" | "err" | ""; advice: string }> = {
  star: { label: "Star", kind: "ok", advice: "Popular and profitable — protect it and feature it." },
  workhorse: { label: "Workhorse", kind: "warn", advice: "Popular but thin margin — try a small price rise or cheaper ingredients." },
  puzzle: { label: "Puzzle", kind: "warn", advice: "Profitable but slow — promote it or move it up the menu." },
  dog: { label: "Dog", kind: "err", advice: "Unpopular and low margin — rework or remove." },
  needs_recipe: { label: "Needs recipe", kind: "", advice: "Add the recipe in Inventory so we can work out the cost." },
};
export function classInfo(c: string) { return CLASS_INFO[c as MenuClass] ?? CLASS_INFO.needs_recipe; }

export interface ProfitRow { item_id: string; name: string; price_cents: number; recipe_cost_cents: number; has_recipe: boolean; margin_cents: number | null; margin_pct: number | null; sold_28d: number; profit_28d_cents: number | null; class: string }
export type ProfitSort = "profit" | "margin" | "sold" | "name";
export function sortProfit(rows: readonly ProfitRow[], by: ProfitSort): ProfitRow[] {
  const n = (v: number | null) => (v == null ? -Infinity : v);
  const out = [...rows];
  out.sort((a, b) => {
    switch (by) {
      case "profit": return n(b.profit_28d_cents) - n(a.profit_28d_cents) || a.name.localeCompare(b.name);
      case "margin": return n(b.margin_pct) - n(a.margin_pct) || a.name.localeCompare(b.name);
      case "sold": return b.sold_28d - a.sold_28d || a.name.localeCompare(b.name);
      default: return a.name.localeCompare(b.name);
    }
  });
  return out;
}
export function classCounts(rows: readonly ProfitRow[]): Record<MenuClass, number> {
  const c: Record<MenuClass, number> = { star: 0, workhorse: 0, puzzle: 0, dog: 0, needs_recipe: 0 };
  for (const r of rows) c[(r.class in c ? r.class : "needs_recipe") as MenuClass]++;
  return c;
}

/** Sentiment label → tag colour and a −1…1 score → percentage for a simple meter. */
export function sentimentKind(label: string): "ok" | "warn" | "err" { return label === "positive" ? "ok" : label === "negative" ? "err" : "warn"; }
export const scoreToPct = (s: number) => Math.round(((Math.max(-1, Math.min(1, s)) + 1) / 2) * 100);

/** Friendly names for the assistant's data sources (`tools_used`). */
export const TOOL_LABELS: Record<string, string> = {
  top_items: "Best sellers (last 30 days)", sales_summary: "Sales summary", low_stock: "Stock levels", profitability: "Menu profitability",
  forecast: "Sales forecast", reviews: "Customer reviews", waste: "Waste & wastage",
};
export const toolLabel = (t: string) => TOOL_LABELS[t] ?? t.replace(/_/g, " ");
