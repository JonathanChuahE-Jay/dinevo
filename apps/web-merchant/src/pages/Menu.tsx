import { useState } from "react";
import { formatMoney, parseMoney, type MenuItem, type Station } from "@ros/api-client";
import { Banner, Modal, useAction, useLoad, useSession } from "@ros/ui";

const ALLERGENS = ["peanuts", "tree_nuts", "milk", "egg", "soy", "wheat_gluten", "fish", "crustaceans", "molluscs", "sesame", "sulphites", "celery", "mustard", "lupin"];

export function MenuPage() {
  const { api, branchId } = useSession();
  const cats = useLoad(() => api.categories(), []);
  const items = useLoad(() => api.items(), []);
  const stations = useLoad<Station[]>(() => (branchId ? api.stations(branchId) : Promise.resolve([])), [branchId]);
  const [edit, setEdit] = useState<MenuItem | "new" | null>(null);
  const [allergenFor, setAllergenFor] = useState<MenuItem | null>(null);
  const [cat, setCat] = useState(""); const ac = useAction();
  const reload = () => { void items.reload(); void cats.reload(); };
  return (
    <>
      <div className="card row gap wrap">
        <h3 style={{ margin: 0 }}>Menu</h3><span className="spacer" />
        <form className="row gap" onSubmit={async (e) => { e.preventDefault(); await ac.run(async () => { await api.createCategory(cat); setCat(""); reload(); }); }}>
          <input placeholder="New category" value={cat} onChange={(e) => setCat(e.target.value)} required /><button disabled={ac.busy}>Add category</button>
        </form>
        <button className="primary" onClick={() => setEdit("new")}>New item</button>
      </div>
      {ac.error && <Banner kind="error">{ac.error}</Banner>}
      <div className="card" style={{ overflow: "auto" }}>
        <table>
          <thead><tr><th>Item</th><th>Category</th><th className="num">Price</th><th>Allergens</th><th>Branch</th><th /></tr></thead>
          <tbody>
            {items.data?.map((i) => (
              <tr key={i.id} style={{ opacity: i.active ? 1 : 0.5 }}>
                <td><b>{i.name}</b><div className="muted small">{i.variants.length ? `${i.variants.length} variants · ` : ""}{i.modifier_groups.map((g) => g.name).join(", ")}</div></td>
                <td>{cats.data?.find((c) => c.id === i.category_id)?.name ?? "—"}</td>
                <td className="num">{formatMoney(i.base_price_cents)}</td>
                <td><AllergenTag item={i} /> <button className="link" onClick={() => setAllergenFor(i)}>edit</button></td>
                <td>{branchId && <BranchToggle itemId={i.id} />}</td>
                <td className="right"><button onClick={() => setEdit(i)}>Edit</button></td>
              </tr>
            ))}
          </tbody>
        </table>
        {items.data?.length === 0 && <p className="muted">No items yet.</p>}
      </div>
      {edit && <ItemModal item={edit === "new" ? null : edit} cats={cats.data ?? []} stations={stations.data ?? []} onClose={() => setEdit(null)} onSaved={() => { setEdit(null); reload(); }} />}
      {allergenFor && <AllergenModal item={allergenFor} onClose={() => setAllergenFor(null)} onSaved={() => { setAllergenFor(null); reload(); }} />}
    </>
  );
}

function AllergenTag({ item }: { item: MenuItem }) {
  const a = item.allergens;
  if (a.status === "unknown") return <span className="tag warn" title="Nobody has confirmed the allergens for this dish">UNKNOWN</span>;
  if (a.status === "not_declared") return <span className="tag ok">none declared</span>;
  return <span className="tag err">{a.allergens.join(", ") || "cross-contact only"}</span>;
}

function BranchToggle({ itemId }: { itemId: string }) {
  const { api, branchId } = useSession();
  const menu = useLoad(() => api.branchMenu(branchId!), [branchId]);
  const it = menu.data?.items.find((x) => x.id === itemId);
  if (!it) return null;
  const avail = it.available !== false;
  return <button className={avail ? "" : "danger"} onClick={async () => { await api.setBranchItem(branchId!, itemId, { available: !avail, price_cents: it.price_cents !== it.base_price_cents ? it.price_cents : null }); await menu.reload(); }}>{avail ? "Available" : "Sold out"}</button>;
}

function ItemModal({ item, cats, stations, onClose, onSaved }: { item: MenuItem | null; cats: { id: string; name: string }[]; stations: Station[]; onClose: () => void; onSaved: () => void }) {
  const { api } = useSession();
  const [f, setF] = useState({ name: item?.name ?? "", price: item ? (item.base_price_cents / 100).toFixed(2) : "", cat: item?.category_id ?? "", station: item?.station_id ?? "", desc: item?.description ?? "", active: item?.active ?? true });
  const act = useAction();
  const [v, setV] = useState({ name: "", price: "0" });
  return (
    <Modal title={item ? `Edit ${item.name}` : "New item"} onClose={onClose}>
      <form className="grid" onSubmit={async (e) => {
        e.preventDefault();
        await act.run(async () => {
          const price = parseMoney(f.price); if (price == null) throw new Error("Enter a valid price");
          const body = { name: f.name, base_price_cents: price, category_id: f.cat || null, station_id: f.station || null, description: f.desc, active: f.active } as any;
          if (item) await api.updateItem(item.id, body); else await api.createItem(body);
          onSaved();
        });
      }}>
        <label>Name<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} required /></label>
        <label>Price (RM)<input inputMode="decimal" value={f.price} onChange={(e) => setF({ ...f, price: e.target.value })} required /></label>
        <label>Category<select value={f.cat} onChange={(e) => setF({ ...f, cat: e.target.value })}><option value="">—</option>{cats.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}</select></label>
        <label>Kitchen station<select value={f.station} onChange={(e) => setF({ ...f, station: e.target.value })}><option value="">Any</option>{stations.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}</select></label>
        <label>Description<input value={f.desc} onChange={(e) => setF({ ...f, desc: e.target.value })} /></label>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.active} onChange={(e) => setF({ ...f, active: e.target.checked })} style={{ minHeight: 0 }} /> Active (shown on menu)</label>
        {act.error && <Banner kind="error">{act.error}</Banner>}
        <button className="primary" disabled={act.busy}>Save</button>
      </form>
      {item && <>
        <hr /><h4>Variants</h4>
        <div className="chips">{item.variants.map((x) => <span className="tag" key={x.id}>{x.name} {x.price_delta_cents ? `+${formatMoney(x.price_delta_cents)}` : ""}</span>)}</div>
        <div className="form">
          <label>Name<input value={v.name} onChange={(e) => setV({ ...v, name: e.target.value })} /></label>
          <label>Extra (RM)<input inputMode="decimal" value={v.price} onChange={(e) => setV({ ...v, price: e.target.value })} /></label>
          <button onClick={async () => { await act.run(async () => { await api.addVariant(item.id, { name: v.name, price_delta_cents: parseMoney(v.price) ?? 0 }); onSaved(); }); }}>Add variant</button>
        </div>
        <ModifierAttach item={item} onSaved={onSaved} />
      </>}
    </Modal>
  );
}

function ModifierAttach({ item, onSaved }: { item: MenuItem; onSaved: () => void }) {
  const { api } = useSession();
  const groups = useLoad(() => api.modifierGroups(), []);
  const [sel, setSel] = useState<string[]>(item.modifier_groups.map((g) => g.id));
  const [g, setG] = useState({ name: "", min: "0", max: "1" }); const [m, setM] = useState({ group: "", name: "", price: "0" });
  const act = useAction();
  return (
    <>
      <hr /><h4>Modifier groups (e.g. Milk, Add-ons)</h4>
      <div className="chips">{groups.data?.map((x) => (
        <label key={x.id}><input type="checkbox" checked={sel.includes(x.id)} onChange={(e) => setSel(e.target.checked ? [...sel, x.id] : sel.filter((y) => y !== x.id))} />{x.name} ({x.modifiers.map((y) => y.name).join("/") || "empty"})</label>
      ))}</div>
      <button onClick={() => act.run(async () => { await api.setItemGroups(item.id, sel); onSaved(); })}>Save attached groups</button>
      <div className="form">
        <label>New group<input value={g.name} onChange={(e) => setG({ ...g, name: e.target.value })} /></label>
        <label>Min<input type="number" min={0} value={g.min} onChange={(e) => setG({ ...g, min: e.target.value })} style={{ width: 70 }} /></label>
        <label>Max<input type="number" min={1} value={g.max} onChange={(e) => setG({ ...g, max: e.target.value })} style={{ width: 70 }} /></label>
        <button onClick={() => act.run(async () => { await api.createModifierGroup({ name: g.name, min_select: +g.min, max_select: +g.max }); setG({ name: "", min: "0", max: "1" }); await groups.reload(); })}>Create group</button>
      </div>
      <div className="form">
        <label>Group<select value={m.group} onChange={(e) => setM({ ...m, group: e.target.value })}><option value="">—</option>{groups.data?.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}</select></label>
        <label>Option<input value={m.name} onChange={(e) => setM({ ...m, name: e.target.value })} /></label>
        <label>Extra (RM)<input inputMode="decimal" value={m.price} onChange={(e) => setM({ ...m, price: e.target.value })} /></label>
        <button onClick={() => act.run(async () => { await api.addModifier(m.group, { name: m.name, price_delta_cents: parseMoney(m.price) ?? 0 }); setM({ ...m, name: "" }); await groups.reload(); })}>Add option</button>
      </div>
      {act.error && <Banner kind="error">{act.error}</Banner>}
    </>
  );
}

function AllergenModal({ item, onClose, onSaved }: { item: MenuItem; onClose: () => void; onSaved: () => void }) {
  const { api } = useSession();
  const a = item.allergens;
  const [status, setStatus] = useState(a.status);
  const [al, setAl] = useState<string[]>(a.allergens);
  const [cc, setCc] = useState<string[]>(a.cross_contact);
  const [ing, setIng] = useState(a.ingredients_text);
  const act = useAction();
  const tog = (arr: string[], set: (v: string[]) => void, k: string) => set(arr.includes(k) ? arr.filter((x) => x !== k) : [...arr, k]);
  return (
    <Modal title={`Allergens — ${item.name}`} onClose={onClose} wide>
      <div className="grid">
        <Banner kind="warn">Only declare what you have confirmed with the kitchen or supplier labels. Customers rely on this. “Unknown” is shown to staff and customers as unknown — never as safe.</Banner>
        <div className="seg" role="group">
          {([["unknown", "Unknown"], ["declared", "Contains allergens"], ["not_declared", "None of the 14 major allergens"]] as const).map(([k, l]) => <button key={k} className={status === k ? "on" : ""} onClick={() => setStatus(k)}>{l}</button>)}
        </div>
        {status === "declared" && <>
          <b>Contains</b><div className="chips">{ALLERGENS.map((k) => <label key={k}><input type="checkbox" checked={al.includes(k)} onChange={() => tog(al, setAl, k)} />{k.replace("_", " ")}</label>)}</div>
          <b>May contain (cross-contact)</b><div className="chips">{ALLERGENS.map((k) => <label key={k}><input type="checkbox" checked={cc.includes(k)} onChange={() => tog(cc, setCc, k)} />{k.replace("_", " ")}</label>)}</div>
        </>}
        {status !== "unknown" && <label>Ingredients (as confirmed)<input value={ing} onChange={(e) => setIng(e.target.value)} /></label>}
        {act.error && <Banner kind="error">{act.error}</Banner>}
        <button className="primary" disabled={act.busy} onClick={() => act.run(async () => { await api.setAllergens(item.id, { status, allergens: status === "declared" ? al : [], cross_contact: status === "declared" ? cc : [], ingredients_text: ing }); onSaved(); })}>
          {status === "unknown" ? "Clear declaration" : "Confirm & save"}</button>
      </div>
    </Modal>
  );
}
