import type { Category, MenuItem } from "./types";

export function filterMenu(items: MenuItem[], query: string, categoryId: string): MenuItem[] {
  const q = query.trim().toLowerCase();
  return items.filter((i) => {
    if (categoryId !== "all" && i.category_id !== categoryId) return false;
    if (!q) return true;
    return i.name.toLowerCase().includes(q) || (i.description ?? "").toLowerCase().includes(q);
  });
}

export interface MenuGroup { id: string; name: string; items: MenuItem[] }

/** Groups items by (sorted) category; items of unknown categories go under "Other". */
export function groupByCategory(sortedCategories: Category[], items: MenuItem[]): MenuGroup[] {
  const known = new Set(sortedCategories.map((c) => c.id));
  const out: MenuGroup[] = sortedCategories.map((c) => ({ id: c.id, name: c.name, items: items.filter((i) => i.category_id === c.id) }));
  const other = items.filter((i) => !known.has(i.category_id));
  if (other.length) out.push({ id: "other", name: "Other", items: other });
  return out.filter((g) => g.items.length > 0);
}
