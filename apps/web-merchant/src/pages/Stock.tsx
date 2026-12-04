import { useState } from "react";
import { Banner, useAction, useLoad, useSession } from "@ros/ui";

export function StockPage() {
  const { api, branchId } = useSession();
  const ing = useLoad(() => api.ingredients(), []);
  const stock = useLoad(() => (branchId ? api.stock(branchId) : Promise.resolve([])), [branchId]);
  const items = useLoad(() => api.items(), []);
  const [f, setF] = useState({ name: "", unit: "g", cost: "0", reorder: "0" });
  const [adj, setAdj] = useState({ ing: "", type: "purchase", qty: "" });
  const [rec, setRec] = useState({ item: "", ing: "", qty: "" });
  const act = useAction();
  const reload = () => { void ing.reload(); void stock.reload(); };
  return (
    <>
      <form className="card grid" onSubmit={async (e) => { e.preventDefault(); await act.run(async () => { await api.createIngredient({ name: f.name, unit: f.unit, cost_per_unit_cents: parseFloat(f.cost) || 0, reorder_level: parseFloat(f.reorder) || 0 }); setF({ ...f, name: "" }); reload(); }); }}>
        <h3>Ingredients</h3>
        <div className="form">
          <label>Name<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} required /></label>
          <label>Unit<input value={f.unit} onChange={(e) => setF({ ...f, unit: e.target.value })} style={{ width: 80 }} /></label>
          <label>Cost per unit (sen)<input inputMode="decimal" value={f.cost} onChange={(e) => setF({ ...f, cost: e.target.value })} style={{ width: 110 }} /></label>
          <label>Reorder at<input inputMode="decimal" value={f.reorder} onChange={(e) => setF({ ...f, reorder: e.target.value })} style={{ width: 100 }} /></label>
          <button disabled={act.busy}>Add</button>
        </div>
      </form>
      <div className="card grid">
        <h3>Stock on hand (this branch)</h3>
        <table><thead><tr><th>Ingredient</th><th className="num">On hand</th><th className="num">Reorder at</th><th /></tr></thead>
          <tbody>{stock.data?.map((s) => <tr key={s.ingredient_id}><td>{s.name}</td><td className="num">{s.qty} {s.unit}</td><td className="num">{s.reorder_level}</td><td>{s.low && <span className="tag err">low</span>}</td></tr>)}</tbody></table>
        <div className="form">
          <label>Ingredient<select value={adj.ing} onChange={(e) => setAdj({ ...adj, ing: e.target.value })}><option value="">—</option>{ing.data?.map((i) => <option key={i.id} value={i.id}>{i.name}</option>)}</select></label>
          <label>Type<select value={adj.type} onChange={(e) => setAdj({ ...adj, type: e.target.value })}><option value="purchase">Purchase (+)</option><option value="wastage">Wastage (−)</option><option value="adjustment">Stocktake adjustment (±)</option></select></label>
          <label>Quantity<input inputMode="decimal" value={adj.qty} onChange={(e) => setAdj({ ...adj, qty: e.target.value })} style={{ width: 100 }} /></label>
          <button onClick={() => act.run(async () => {
            let q = Math.abs(parseFloat(adj.qty)); if (!(q > 0) && adj.type !== "adjustment") throw new Error("Enter a quantity");
            if (adj.type === "adjustment") q = parseFloat(adj.qty); else if (adj.type === "wastage") q = -q;
            await api.adjustStock(branchId!, { ingredient_id: adj.ing, type: adj.type as any, qty_delta: q }); setAdj({ ...adj, qty: "" }); reload();
          })}>Record</button>
        </div>
      </div>
      <div className="card grid">
        <h3>Recipe (stock is deducted automatically when the dish is sold)</h3>
        <div className="form">
          <label>Dish<select value={rec.item} onChange={async (e) => setRec({ ...rec, item: e.target.value })}><option value="">—</option>{items.data?.map((i) => <option key={i.id} value={i.id}>{i.name}</option>)}</select></label>
          <label>Ingredient<select value={rec.ing} onChange={(e) => setRec({ ...rec, ing: e.target.value })}><option value="">—</option>{ing.data?.map((i) => <option key={i.id} value={i.id}>{i.name} ({i.unit})</option>)}</select></label>
          <label>Qty per dish<input inputMode="decimal" value={rec.qty} onChange={(e) => setRec({ ...rec, qty: e.target.value })} style={{ width: 100 }} /></label>
          <button onClick={() => act.run(async () => {
            const cur = await api.recipe(rec.item);
            const next = [...cur.filter((l) => l.ingredient_id !== rec.ing), { ingredient_id: rec.ing, qty: parseFloat(rec.qty) }];
            await api.setRecipe(rec.item, next); setRec({ ...rec, qty: "" });
          })}>Add to recipe</button>
        </div>
      </div>
      {act.error && <Banner kind="error">{act.error}</Banner>}
    </>
  );
}
