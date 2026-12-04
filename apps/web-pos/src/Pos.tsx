import { useEffect, useMemo, useState } from "react";
import { formatMoney, lineTotal, newId, priceOrder, configFromBranch, unitPrice, validateSelection, type CartLine, type MenuItem, type OrderType, type Table } from "@ros/api-client";
import { Icon, Banner, Modal, TopBar, errMsg, useAction, useSession } from "@ros/ui";
import type { LocalOrder, PosStore, Snapshot } from "./store";
import { PayModal } from "./PayModal";
import { ShiftPanel, useShift } from "./Shift";
import { OrdersPanel } from "./Orders";

const RM = (c: number) => formatMoney(c);

export function Pos({ store, snap, branchId }: { store: PosStore; snap: Snapshot; branchId: string }) {
  const { can } = useSession();
  const [cart, setCart] = useState<CartLine[]>([]);
  const [cat, setCat] = useState<string | "all">("all");
  const [type, setType] = useState<OrderType>("takeaway");
  const [table, setTable] = useState<Table | null>(null);
  const [active, setActive] = useState<LocalOrder | null>(null); // an order we are adding to
  const [picking, setPicking] = useState<MenuItem | null>(null);
  const [paying, setPaying] = useState<LocalOrder | null>(null);
  const [tablePicker, setTablePicker] = useState(false);
  const [panel, setPanel] = useState<"none" | "orders" | "shift">("none");
  const [discount, setDiscount] = useState<{ percentBps?: number; fixedCents?: number }>({});
  const [search, setSearch] = useState("");
  const send = useAction();
  const shift = useShift(store, branchId);

  const menu = snap.menu;
  const items = useMemo(() => {
    const q = search.trim().toLowerCase();
    return (menu?.items ?? []).filter((i) => (cat === "all" || i.category_id === cat) && (!q || i.name.toLowerCase().includes(q)));
  }, [menu, cat, search]);

  const cfg = snap.branch ? configFromBranch(snap.branch) : { taxRateBps: 0, serviceChargeBps: 0, taxInclusive: false, rounding: false };
  const unsentSub = cart.reduce((a, l) => a + lineTotal(l), 0);
  const existingSub = active ? active.lines.reduce((a, l) => a + l.unitCents * l.qty, 0) : 0;
  const totals = priceOrder(unsentSub + existingSub, active ? active.discount : discount, cfg);

  function addItem(item: MenuItem) {
    if (item.available === false) return;
    const needsOptions = item.variants.some((v) => v.active) || item.modifier_groups.length > 0;
    if (needsOptions) { setPicking(item); return; }
    addLine({ id: newId(), item, modifierIds: [], qty: 1, note: "" });
  }
  function addLine(l: CartLine) {
    setCart((c) => {
      const same = c.find((x) => x.item.id === l.item.id && x.variantId === l.variantId && !x.note && !l.note && [...x.modifierIds].sort().join() === [...l.modifierIds].sort().join());
      return same ? c.map((x) => (x === same ? { ...x, qty: x.qty + l.qty } : x)) : [...c, l];
    });
  }
  const setQty = (id: string, d: number) => setCart((c) => c.flatMap((x) => (x.id !== id ? [x] : x.qty + d <= 0 ? [] : [{ ...x, qty: x.qty + d }])));

  async function sendOrder(thenPay: boolean) {
    if (type === "dine_in" && !table && !active) { setTablePicker(true); return; }
    const o = await send.run(() => store.sendOrder({ existing: active ?? undefined, cart, type, table: table ?? undefined, discount: active ? undefined : discount }));
    if (!o) return;
    setCart([]); setDiscount({});
    if (thenPay) setPaying(o); else { setActive(null); setTable(null); }
  }
  function reset() { setCart([]); setActive(null); setTable(null); setDiscount({}); }

  const tablesBusy = new Set(snap.open.filter((o) => o.status !== "closed" && o.tableId).map((o) => o.tableId!));
  const openCount = snap.open.filter((o) => o.status !== "closed").length;

  return (
    <div className="pos">
      <TopBar title="POS">
        <button onClick={() => setPanel("orders")}><Icon name="receipt" size={18} /> Orders{openCount ? ` (${openCount})` : ""}</button>
        {can("shift.manage") && <button onClick={() => setPanel("shift")}><Icon name="clock" size={18} /> {shift.current ? "Shift" : "Open shift"}</button>}
      </TopBar>
      <StatusBar snap={snap} store={store} />
      <div className="pos-main">
        <section className="catalog">
          <div className="row gap wrap">
            <input placeholder="Search menu…" value={search} onChange={(e) => setSearch(e.target.value)} style={{ flex: 1, minWidth: 160 }} aria-label="Search menu" />
          </div>
          <div className="cats">
            <button aria-pressed={cat === "all"} className={cat === "all" ? "on" : ""} onClick={() => setCat("all")}>All</button>
            {menu?.categories.map((c) => <button key={c.id} aria-pressed={cat === c.id} className={cat === c.id ? "on" : ""} onClick={() => setCat(c.id)}>{c.name}</button>)}
          </div>
          {!menu && <Banner kind="warn">No menu cached yet. Connect to the internet once to download it.</Banner>}
          <div className="items">
            {items.map((i) => (
              <button key={i.id} className={`item ${i.available === false ? "off" : ""}`} onClick={() => addItem(i)} disabled={i.available === false}>
                <strong>{i.name}</strong>
                <span className="price">{RM(i.price_cents ?? i.base_price_cents)}{i.available === false ? " · sold out" : ""}</span>
                <AllergenHint item={i} />
              </button>
            ))}
            {menu && items.length === 0 && <p className="muted">No items.</p>}
          </div>
        </section>

        <aside className="cart">
          <div className="cart-head">
            <div className="row gap">
              <div className="seg" role="group" aria-label="Order type">
                {(["takeaway", "dine_in", "pickup"] as OrderType[]).map((t) => (
                  <button key={t} aria-pressed={type === t} className={type === t ? "on" : ""} disabled={!!active} onClick={() => { setType(t); if (t !== "dine_in") setTable(null); }}>
                    {t === "dine_in" ? "Dine-in" : t === "takeaway" ? "Takeaway" : "Pickup"}
                  </button>
                ))}
              </div>
              {type === "dine_in" && <button onClick={() => setTablePicker(true)} disabled={!!active}>{table ? `Table ${table.name}` : "Pick table"}</button>}
            </div>
            {active && <Banner kind="info">Adding to order {active.serverNo ? `#${active.serverNo}` : active.localRef} <button className="link" onClick={reset}>cancel</button></Banner>}
          </div>
          <div className="cart-lines">
            {active?.lines.map((l) => (
              <div key={l.id} className="cart-line"><span>{l.qty}× {l.name}{l.variantName ? ` (${l.variantName})` : ""}</span><span className="right">{RM(l.unitCents * l.qty)}</span>
                <span className="sub">sent to kitchen{l.modifierNames.length ? ` · ${l.modifierNames.join(", ")}` : ""}</span></div>
            ))}
            {cart.map((l) => (
              <div key={l.id} className="cart-line">
                <span><strong>{l.item.name}</strong>{l.item.variants.find((v) => v.id === l.variantId) ? ` (${l.item.variants.find((v) => v.id === l.variantId)!.name})` : ""}</span>
                <span className="right">{RM(lineTotal(l))}</span>
                <span className="sub row gap">
                  <span className="qty"><button aria-label={`Decrease ${l.item.name} quantity`} onClick={() => setQty(l.id, -1)}><Icon name="minus" size={16} /></button><b>{l.qty}</b><button aria-label={`Increase ${l.item.name} quantity`} onClick={() => setQty(l.id, 1)}><Icon name="plus" size={16} /></button></span>
                  <span>{l.item.modifier_groups.flatMap((g) => g.modifiers).filter((m) => l.modifierIds.includes(m.id)).map((m) => m.name).join(", ")}</span>
                  {l.note && <em>“{l.note}”</em>}
                </span>
              </div>
            ))}
            {cart.length === 0 && !active && <p className="muted">Tap items to add them.</p>}
          </div>
          <div className="cart-foot">
            <div className="totals">
              <div className="row"><span>Subtotal</span><span>{RM(totals.subtotal)}</span></div>
              {totals.discount > 0 && <div className="row"><span>Discount</span><span>−{RM(totals.discount)}</span></div>}
              {totals.service > 0 && <div className="row"><span>Service charge</span><span>{RM(totals.service)}</span></div>}
              {totals.tax > 0 && <div className="row"><span>{snap.branch?.tax_label ?? "Tax"}{cfg.taxInclusive ? " (incl.)" : ""}</span><span>{RM(totals.tax)}</span></div>}
              {totals.rounding !== 0 && <div className="row"><span>Rounding</span><span>{RM(totals.rounding)}</span></div>}
              <div className="row grand"><span>Total</span><span>{RM(totals.total)}</span></div>
            </div>
            {!active && can("discount.apply") && cart.length > 0 && <DiscountControl value={discount} onChange={setDiscount} />}
            {send.error && <Banner kind="error">{send.error}</Banner>}
            <div className="row gap">
              <button disabled={cart.length === 0 || send.busy} onClick={() => sendOrder(false)} style={{ flex: 1 }}>Send</button>
              {can("payment.take") && <button className="primary" disabled={(cart.length === 0 && !active) || send.busy} style={{ flex: 1 }}
                onClick={() => (cart.length === 0 && active ? setPaying(active) : sendOrder(true))}>Send &amp; Pay</button>}
            </div>
            {cart.length > 0 && <button className="ghost" onClick={reset}>Clear</button>}
          </div>
        </aside>
      </div>

      {picking && <OptionsModal item={picking} onClose={() => setPicking(null)} onAdd={(l) => { addLine(l); setPicking(null); }} />}
      {tablePicker && (
        <Modal title="Choose a table" onClose={() => setTablePicker(false)}>
          <div className="tables">
            {snap.tables.filter((t) => t.active).map((t) => (
              <button key={t.id} className={tablesBusy.has(t.id) ? "busy" : ""} onClick={() => {
                const existing = snap.open.find((o) => o.tableId === t.id && o.status !== "closed");
                if (existing) { setActive(existing); setType("dine_in"); setTable(t); } else { setTable(t); setActive(null); }
                setTablePicker(false);
              }}>
                <strong>{t.name}</strong><br /><span className="muted small">{tablesBusy.has(t.id) ? "occupied · add" : `${t.seats} seats`}</span>
              </button>
            ))}
            {snap.tables.length === 0 && <p className="muted">No tables set up. Ask a manager to add tables in the Merchant Portal.</p>}
          </div>
        </Modal>
      )}
      {paying && <PayModal store={store} order={snap.open.find((o) => o.id === paying.id) ?? paying} onClose={() => { setPaying(null); reset(); }} />}
      {panel === "orders" && <OrdersPanel store={store} snap={snap} onClose={() => setPanel("none")} onAdd={(o) => { setActive(o); setType(o.type); setPanel("none"); }} onPay={(o) => { setPanel("none"); setPaying(o); }} />}
      {panel === "shift" && <ShiftPanel store={store} shift={shift} branchId={branchId} onClose={() => setPanel("none")} />}
    </div>
  );
}

function AllergenHint({ item }: { item: MenuItem }) {
  const a = item.allergens;
  if (a.status === "declared") return <span className="allergen warn">Contains: {a.allergens.map((x) => x.replace(/_/g, " ")).join(", ") || "—"}{a.cross_contact.length ? ` · may contain ${a.cross_contact.map((x) => x.replace(/_/g, " ")).join(", ")}` : ""}</span>;
  if (a.status === "not_declared") return <span className="allergen">No declared allergens</span>;
  return <span className="allergen">Allergens: unknown</span>;
}

function DiscountControl({ value, onChange }: { value: { percentBps?: number; fixedCents?: number }; onChange: (v: { percentBps?: number; fixedCents?: number }) => void }) {
  const [open, setOpen] = useState(false);
  const [mode, setMode] = useState<"pct" | "amt">("pct");
  const [n, setN] = useState("");
  if (!open) return <button className="ghost" onClick={() => setOpen(true)}>{value.percentBps || value.fixedCents ? "Change discount" : "Add discount"}</button>;
  return (
    <div className="row gap">
      <div className="seg"><button className={mode === "pct" ? "on" : ""} onClick={() => setMode("pct")}>%</button><button className={mode === "amt" ? "on" : ""} onClick={() => setMode("amt")}>RM</button></div>
      <input inputMode="decimal" value={n} onChange={(e) => setN(e.target.value)} style={{ width: 90 }} aria-label="Discount value" />
      <button onClick={() => {
        const v = parseFloat(n);
        if (!(v >= 0)) return;
        onChange(mode === "pct" ? { percentBps: Math.min(10000, Math.round(v * 100)) } : { fixedCents: Math.round(v * 100) });
        setOpen(false);
      }}>Apply</button>
      <button className="ghost" onClick={() => { onChange({}); setOpen(false); setN(""); }}>Remove</button>
    </div>
  );
}

function OptionsModal({ item, onClose, onAdd }: { item: MenuItem; onClose: () => void; onAdd: (l: CartLine) => void }) {
  const [variantId, setVariantId] = useState<string | undefined>(item.variants.filter((v) => v.active).length === 1 ? item.variants.find((v) => v.active)!.id : undefined);
  const [mods, setMods] = useState<string[]>([]);
  const [qty, setQty] = useState(1);
  const [note, setNote] = useState("");
  const err = validateSelection(item, variantId, mods);
  const line: CartLine = { id: newId(), item, variantId, modifierIds: mods, qty, note: note.trim() };
  function toggle(gid: string, mid: string, max: number) {
    const g = item.modifier_groups.find((x) => x.id === gid)!;
    setMods((cur) => {
      if (cur.includes(mid)) return cur.filter((x) => x !== mid);
      const inGroup = cur.filter((x) => g.modifiers.some((m) => m.id === x));
      return max === 1 ? [...cur.filter((x) => !inGroup.includes(x)), mid] : inGroup.length >= max ? cur : [...cur, mid];
    });
  }
  return (
    <Modal title={item.name} onClose={onClose}>
      <div className="opts grid">
        {item.variants.some((v) => v.active) && (
          <fieldset><legend>Size</legend>
            {item.variants.filter((v) => v.active).map((v) => (
              <label className="opt" key={v.id}><input type="radio" name="variant" checked={variantId === v.id} onChange={() => setVariantId(v.id)} />{v.name}{v.price_delta_cents ? ` (+${RM(v.price_delta_cents)})` : ""}</label>
            ))}
          </fieldset>
        )}
        {item.modifier_groups.map((g) => (
          <fieldset key={g.id}><legend>{g.name} <span className="muted small">{g.min_select ? `pick ${g.min_select === g.max_select ? g.min_select : `${g.min_select}–${g.max_select}`}` : `up to ${g.max_select}`}</span></legend>
            {g.modifiers.filter((m) => m.active).map((m) => (
              <label className="opt" key={m.id}>
                <input type={g.max_select === 1 ? "radio" : "checkbox"} name={g.id} checked={mods.includes(m.id)} onChange={() => toggle(g.id, m.id, g.max_select)} />
                {m.name}{m.price_delta_cents ? ` (+${RM(m.price_delta_cents)})` : ""}
              </label>
            ))}
          </fieldset>
        ))}
        <label>Note for kitchen<input value={note} onChange={(e) => setNote(e.target.value)} maxLength={120} /></label>
        <AllergenHint item={item} />
        <div className="row gap"><span className="qty"><button onClick={() => setQty(Math.max(1, qty - 1))}>−</button><b>{qty}</b><button onClick={() => setQty(qty + 1)}>+</button></span>
          <span className="spacer" /><b>{RM(unitPrice(line) * qty)}</b></div>
        {err && <Banner kind="warn">{err}</Banner>}
        <button className="primary" disabled={!!err} onClick={() => onAdd(line)}>Add to order</button>
      </div>
    </Modal>
  );
}

function StatusBar({ snap, store }: { snap: Snapshot; store: PosStore }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => { const t = setInterval(() => setNow(Date.now()), 15000); return () => clearInterval(t); }, []);
  void now;
  return (
    <div className={`status-bar ${snap.online ? "" : "offline"}`}>
      <span className="dot" />
      {snap.online ? <span>Online</span> : <strong>OFFLINE — sales are saved on this device and will sync automatically</strong>}
      {snap.pending > 0 && <span className="tag warn">{snap.pending} waiting to sync</span>}
      {snap.failed > 0 && <span className="tag err">{snap.failed} need attention</span>}
      {snap.review > 0 && <span className="tag warn">{snap.review} flagged for manager review</span>}
      {snap.syncing && <span className="muted">syncing…</span>}
      <span className="spacer" />
      {(snap.pending > 0 || snap.failed > 0) && snap.online && <button onClick={() => void store.sync()}>Sync now</button>}
      <button className="ghost" onClick={() => void store.refreshReference()} disabled={!snap.online}>Refresh menu</button>
    </div>
  );
}
