import { useMemo, useState } from "react";
import { formatMoney } from "@ros/api-client";
import type { Category, MenuItem } from "../lib/types";
import { allergenText, ALLERGEN_DISCLAIMER } from "../lib/allergens";
import { filterMenu, groupByCategory } from "../lib/menu";

export function AllergenLine({ item }: { item: MenuItem }) {
  const t = allergenText(item.allergens);
  return (
    <p className={`qr-allergen ${t.tone}`}>
      <span>{t.primary}</span>
      {t.secondary ? <span className="qr-allergen-cross"> · {t.secondary}</span> : null}
    </p>
  );
}

export function Menu({ categories, items, currency, canOrder, onPick }: {
  categories: Category[]; items: MenuItem[]; currency: string; canOrder: boolean; onPick: (i: MenuItem) => void;
}) {
  const [cat, setCat] = useState<string>("all");
  const [q, setQ] = useState("");

  const sorted = useMemo(() => [...categories].sort((a, b) => a.sort - b.sort || a.name.localeCompare(b.name)), [categories]);
  const filtered = useMemo(() => filterMenu(items, q, cat), [items, q, cat]);
  const groups = useMemo(() => groupByCategory(sorted, filtered), [sorted, filtered]);

  return (
    <section aria-label="Menu" className="qr-menu">
      <div className="qr-search">
        <label className="qr-sr" htmlFor="qr-search-input">Search the menu</label>
        <input id="qr-search-input" type="search" inputMode="search" placeholder="Search the menu" value={q} onChange={(e) => setQ(e.target.value)} autoComplete="off" />
      </div>
      <div className="qr-chips" role="group" aria-label="Categories">
        <button type="button" className={`qr-chip ${cat === "all" ? "on" : ""}`} aria-pressed={cat === "all"} onClick={() => setCat("all")}>All</button>
        {sorted.map((c) => (
          <button type="button" key={c.id} className={`qr-chip ${cat === c.id ? "on" : ""}`} aria-pressed={cat === c.id} onClick={() => setCat(c.id)}>{c.name}</button>
        ))}
      </div>

      {groups.length === 0 ? <p className="qr-empty" role="status">No dishes match your search.</p> : null}

      {groups.map((g) => (
        <div key={g.id} className="qr-group">
          <h2 className="qr-group-title">{g.name}</h2>
          <ul className="qr-items">
            {g.items.map((it) => {
              const sold = it.available === false;
              const disabled = sold || !canOrder;
              const hasChoices = (it.variants ?? []).some((v) => v.active) || (it.modifier_groups ?? []).length > 0;
              return (
                <li key={it.id} className={`qr-item ${sold ? "sold" : ""}`}>
                  <button type="button" className="qr-item-btn" disabled={disabled} onClick={() => onPick(it)} aria-label={`${it.name}, ${hasChoices ? "from " : ""}${formatMoney(it.price_cents, currency)}${sold ? ", sold out" : ""}`}>
                    <span className="qr-item-main">
                      <span className="qr-item-name">{it.name}</span>
                      {it.description ? <span className="qr-item-desc">{it.description}</span> : null}
                    </span>
                    <span className="qr-item-price">{hasChoices ? "from " : ""}{formatMoney(it.price_cents, currency)}</span>
                  </button>
                  <AllergenLine item={it} />
                  {sold ? <span className="tag err qr-soldout">Sold out</span> : null}
                </li>
              );
            })}
          </ul>
        </div>
      ))}

      <p className="qr-disclaimer">{ALLERGEN_DISCLAIMER}</p>
    </section>
  );
}
