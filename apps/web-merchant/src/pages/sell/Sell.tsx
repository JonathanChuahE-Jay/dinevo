import { useState } from "react";
import { formatMoney, newId, today } from "@ros/api-client";
import { Banner, useSession } from "@ros/ui";
import { Card, Load, Page, Status, Tag, useApi, useSubmit } from "../../components/kit";
import { fmtDateTime } from "../../lib/format";
import { EMPLOYMENT, cartLines, cartSet, cartTotal, cateringPackagePayload, collectPayload, jobPayload, poPayload, quotePayload, receivePayload, requestActions, subscriptionPlanPayload, surplusOfferPayload, type Cart, type Listing, type ReceiveRow } from "../../lib/payloads";
import { maskCode } from "../../lib/format";
import { ok, fail } from "../../lib/result";

/* ---------- Gift cards ---------- */
export function GiftCardsPage() {
  const { api } = useSession();
  const q = useApi(() => api.get<any[]>("/gift-cards"), []);
  const s = useSubmit();
  return (
    <Page title="Gift cards" intro="Customers buy gift cards online; you see the balance, never the full code.">
      <Status error={s.error} done={s.done} />
      <Load q={q} empty={<p className="muted">No gift cards sold yet.</p>}>{(rows) => <table><thead><tr><th>Card</th><th className="num">Value</th><th className="num">Balance</th><th>Status</th><th>Sold</th><th /></tr></thead><tbody>{rows.map((g) => (
        <tr key={g.id}><td><code>{maskCode(g.code_last4)}</code></td><td className="num">{formatMoney(g.initial_cents)}</td><td className="num">{formatMoney(g.balance_cents)}</td><td><Tag kind={g.status === "active" ? "ok" : "err"}>{g.status}</Tag></td><td>{fmtDateTime(g.created_at)}</td>
          <td>{g.status === "active" && <button className="small" onClick={() => { const r = prompt("Reason for voiding this card (recorded in the audit log)?") ?? ""; void s.submit(r.trim() ? ok({ reason: r.trim() }) : fail("A reason is required."), (p) => api.post(`/gift-cards/${g.id}/void`, p), "Card voided.", () => void q.reload()); }}>Void</button>}</td></tr>))}</tbody></table>}</Load>
      <Banner kind="info">Cashiers redeem a card from the POS order screen. Gift-card sales are a liability until redeemed, not income.</Banner>
    </Page>
  );
}

/* ---------- Subscriptions ---------- */
export function SubscriptionsPage() {
  const { api } = useSession();
  const plans = useApi(() => api.get<any[]>("/subscription-plans"), []);
  const subs = useApi(() => api.get<any[]>("/subscriptions"), []);
  const [f, setF] = useState({ name: "", price: "", meals: "10", max_meal: "", period_days: "30" });
  const s = useSubmit();
  return (
    <Page title="Meal subscriptions" intro="Customers pay monthly for a set number of meals. Unused meals expire each period.">
      <Card title="New plan">
        <form className="form" onSubmit={(e) => { e.preventDefault(); void s.submit(subscriptionPlanPayload(f), (p) => api.post("/subscription-plans", p), "Plan created.", () => { setF({ ...f, name: "", price: "", max_meal: "" }); void plans.reload(); }); }}>
          <label>Name<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></label><label>Price (RM)<input value={f.price} onChange={(e) => setF({ ...f, price: e.target.value })} /></label>
          <label>Meals<input style={{ width: 70 }} value={f.meals} onChange={(e) => setF({ ...f, meals: e.target.value })} /></label><label>Max per meal (RM)<input value={f.max_meal} onChange={(e) => setF({ ...f, max_meal: e.target.value })} /></label>
          <label>Period (days)<input style={{ width: 80 }} value={f.period_days} onChange={(e) => setF({ ...f, period_days: e.target.value })} /></label><button className="primary" disabled={s.busy}>Create</button>
        </form><Status error={s.error} done={s.done} /><p className="muted small">Price and meals can't be changed once sold — create a new plan instead.</p>
      </Card>
      <Card title="Plans"><Load q={plans} empty={<p className="muted">No plans.</p>}>{(rows) => <table><tbody>{rows.map((p) => <tr key={p.id}><td><b>{p.name}</b></td><td>{formatMoney(p.price_cents)} / {p.period_days} d</td><td>{p.meals_per_period} meals × up to {formatMoney(p.max_meal_value_cents)}</td><td>{p.active ? <button className="small" onClick={async () => { await api.patch(`/subscription-plans/${p.id}`, { active: false }); void plans.reload(); }}>Stop selling</button> : <Tag>stopped</Tag>}</td></tr>)}</tbody></table>}</Load></Card>
      <Card title="Subscribers"><Load q={subs} empty={<p className="muted">No subscribers yet.</p>}>{(rows) => <table><thead><tr><th>Plan</th><th>Status</th><th className="num">Credits left</th><th>Period ends</th></tr></thead><tbody>{rows.map((x) => <tr key={x.id}><td>{x.plan}</td><td><Tag kind={x.status === "active" ? "ok" : "warn"}>{x.status}</Tag></td><td className="num">{x.credits}</td><td>{fmtDateTime(x.period_end)}</td></tr>)}</tbody></table>}</Load></Card>
    </Page>
  );
}

/* ---------- Surplus ---------- */
export function SurplusPage() {
  const { api, branchId } = useSession();
  const q = useApi(() => api.get<any[]>("/surplus/offers"), []);
  const [f, setF] = useState({ branch_id: branchId ?? "", title: "", description: "", original: "", price: "", qty: "5", pickup_from: "", pickup_until: "" });
  const s = useSubmit();
  const c = useSubmit();
  const [code, setCode] = useState("");
  return (
    <Page title="Surplus food" intro="Sell end-of-day food at a discount. Unclaimed portions are refunded to customers automatically.">
      <Card title="Collect a pickup">
        <form className="row gap" onSubmit={(e) => { e.preventDefault(); void c.submit(collectPayload(code), (p) => api.post<{ title: string; qty: number }>("/surplus/collect", p), "", (r) => { setCode(""); c.setDone(`Hand over ${r.qty} × ${r.title}.`); }); }}>
          <input value={code} onChange={(e) => setCode(e.target.value)} placeholder="Pickup code" aria-label="Pickup code" /><button className="primary" disabled={c.busy}>Mark collected</button></form><Status error={c.error} done={c.done} />
      </Card>
      <Card title="New offer">
        <form className="form" onSubmit={(e) => { e.preventDefault(); void s.submit(surplusOfferPayload(f), (p) => api.post("/surplus/offers", p), "Offer published.", () => { setF({ ...f, title: "", description: "", original: "", price: "" }); void q.reload(); }); }}>
          <label>Title<input value={f.title} onChange={(e) => setF({ ...f, title: e.target.value })} placeholder="Surprise bag" /></label><label>Normal value (RM)<input value={f.original} onChange={(e) => setF({ ...f, original: e.target.value })} /></label>
          <label>Sale price (RM)<input value={f.price} onChange={(e) => setF({ ...f, price: e.target.value })} /></label><label>Portions<input style={{ width: 70 }} value={f.qty} onChange={(e) => setF({ ...f, qty: e.target.value })} /></label>
          <label>Pickup from<input type="datetime-local" value={f.pickup_from} onChange={(e) => setF({ ...f, pickup_from: e.target.value })} /></label><label>Pickup until<input type="datetime-local" value={f.pickup_until} onChange={(e) => setF({ ...f, pickup_until: e.target.value })} /></label>
          <label>Details<input value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} /></label><button className="primary" disabled={s.busy}>Publish</button>
        </form><Status error={s.error} done={s.done} /><Banner kind="warn">Food must be safe to eat and described accurately, including allergens. Declare allergens in the details.</Banner>
      </Card>
      <Card title="Offers"><Load q={q} empty={<p className="muted">No offers yet.</p>}>{(rows) => <table><thead><tr><th>Offer</th><th className="num">Price</th><th className="num">Left</th><th>Pickup</th><th /></tr></thead><tbody>{rows.map((o) => <tr key={o.id}><td><b>{o.title}</b></td><td className="num">{formatMoney(o.price_cents)} <span className="muted small"><s>{formatMoney(o.original_cents)}</s></span></td><td className="num">{o.qty_left}/{o.qty_total}</td><td>{fmtDateTime(o.pickup_from)} – {fmtDateTime(o.pickup_until)}</td><td>{o.active ? <button className="small" onClick={async () => { await api.post(`/surplus/offers/${o.id}/close`); void q.reload(); }}>Close</button> : <Tag>closed</Tag>}</td></tr>)}</tbody></table>}</Load></Card>
    </Page>
  );
}

/* ---------- Catering ---------- */
export function CateringPage() {
  const { api } = useSession();
  const pk = useApi(() => api.get<any[]>("/catering/packages"), []);
  const rq = useApi(() => api.get<any[]>("/catering/requests"), []);
  const [f, setF] = useState({ name: "", description: "", per_head: "", min_pax: "10", max_pax: "200", lead_days: "3" });
  const s = useSubmit();
  const act = useSubmit();
  const [quote, setQuote] = useState<Record<string, { q: string; d: string }>>({});
  return (
    <Page title="Catering & events" intro="Packages with fixed prices are quoted automatically; custom requests get your quote.">
      <Card title="New package"><form className="form" onSubmit={(e) => { e.preventDefault(); void s.submit(cateringPackagePayload(f), (p) => api.post("/catering/packages", p), "Package created.", () => { setF({ ...f, name: "", description: "", per_head: "" }); void pk.reload(); }); }}>
        <label>Name<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></label><label>Per head (RM)<input value={f.per_head} onChange={(e) => setF({ ...f, per_head: e.target.value })} /></label>
        <label>Min<input style={{ width: 60 }} value={f.min_pax} onChange={(e) => setF({ ...f, min_pax: e.target.value })} /></label><label>Max<input style={{ width: 60 }} value={f.max_pax} onChange={(e) => setF({ ...f, max_pax: e.target.value })} /></label>
        <label>Lead days<input style={{ width: 60 }} value={f.lead_days} onChange={(e) => setF({ ...f, lead_days: e.target.value })} /></label><label>Description<input value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} /></label><button className="primary" disabled={s.busy}>Add</button></form><Status error={s.error} done={s.done} />
        <Load q={pk}>{(rows) => <div className="chips">{rows.map((p) => <Tag key={p.id}>{p.name} · {formatMoney(p.price_per_head_cents)}/head</Tag>)}</div>}</Load></Card>
      <Card title="Requests"><Status error={act.error} /><Load q={rq} empty={<p className="muted">No requests yet.</p>}>{(rows) => <table><thead><tr><th>Event</th><th className="num">Guests</th><th>Quote</th><th>Status</th><th /></tr></thead><tbody>{rows.map((r) => { const acts = requestActions(r.status); const qd = quote[r.id] ?? { q: "", d: "" }; return (
        <tr key={r.id}><td><b>{r.kind.replace("_", " ")}</b> · {fmtDateTime(r.event_at)}<div className="muted small">{r.contact_name} · {r.contact_phone}{r.notes ? ` · ${r.notes}` : ""}</div></td><td className="num">{r.pax}</td>
          <td>{r.quote_cents != null ? <>{formatMoney(r.quote_cents)}{r.deposit_cents ? <div className="muted small">deposit {formatMoney(r.deposit_cents)} ({r.deposit_status})</div> : null}</> : "—"}</td><td><Tag kind={r.status === "accepted" ? "ok" : ""}>{r.status}</Tag></td>
          <td className="grid">{acts.includes("quote") && <span className="row gap wrap"><input style={{ width: 90 }} placeholder="Quote RM" value={qd.q} onChange={(e) => setQuote({ ...quote, [r.id]: { ...qd, q: e.target.value } })} /><input style={{ width: 90 }} placeholder="Deposit RM" value={qd.d} onChange={(e) => setQuote({ ...quote, [r.id]: { ...qd, d: e.target.value } })} /><button className="small" onClick={() => void act.submit(quotePayload(qd.q, qd.d), (p) => api.post(`/catering/requests/${r.id}/quote`, p), "", () => void rq.reload())}>Send quote</button></span>}
            <span className="row gap">{acts.includes("complete") && <button className="small" onClick={() => void act.submit(ok(1), () => api.post(`/catering/requests/${r.id}/complete`), "", () => void rq.reload())}>Mark done</button>}{acts.includes("decline") && <button className="small" onClick={() => confirm("Decline? Any deposit is refunded in full.") && void act.submit(ok(1), () => api.post(`/catering/requests/${r.id}/decline`), "", () => void rq.reload())}>Decline</button>}</span></td></tr>); })}</tbody></table>}</Load></Card>
    </Page>
  );
}

/* ---------- Recruitment ---------- */
export function JobsPage() {
  const { api } = useSession();
  const q = useApi(() => api.get<any[]>("/jobs"), []);
  const [f, setF] = useState({ title: "", description: "", employment_type: "full_time", pay_min: "", pay_max: "", closes_at: "", branch_id: "" });
  const s = useSubmit();
  const [open, setOpen] = useState<string | null>(null);
  return (
    <Page title="Recruitment" intro="Post jobs to the customer app. Applicant details are visible only to you.">
      <Card title="New job"><form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(jobPayload(f), (p) => api.post("/jobs", p), "Job posted.", () => { setF({ ...f, title: "", description: "" }); void q.reload(); }); }}>
        <div className="form"><label>Title<input value={f.title} onChange={(e) => setF({ ...f, title: e.target.value })} /></label><label>Type<select value={f.employment_type} onChange={(e) => setF({ ...f, employment_type: e.target.value })}>{EMPLOYMENT.map((x) => <option key={x}>{x}</option>)}</select></label><label>Pay min (RM/mo)<input value={f.pay_min} onChange={(e) => setF({ ...f, pay_min: e.target.value })} /></label><label>Pay max<input value={f.pay_max} onChange={(e) => setF({ ...f, pay_max: e.target.value })} /></label><label>Closes<input type="datetime-local" value={f.closes_at} onChange={(e) => setF({ ...f, closes_at: e.target.value })} /></label></div>
        <label>Description<textarea rows={3} value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} /></label><Status error={s.error} done={s.done} /><div><button className="primary" disabled={s.busy}>Post job</button></div></form></Card>
      <Card title="Jobs"><Load q={q} empty={<p className="muted">No jobs yet.</p>}>{(rows) => <div className="grid">{rows.map((j) => (
        <div key={j.id} className="card grid"><div className="row gap wrap"><b>{j.title}</b><Tag kind={j.status === "open" ? "ok" : ""}>{j.status}</Tag><span className="muted">{j.applicants} applicant{j.applicants === 1 ? "" : "s"}</span><span className="spacer" /><button className="small" onClick={() => setOpen(open === j.id ? null : j.id)}>Applicants</button>{j.status === "open" && <button className="small" onClick={async () => { await api.post(`/jobs/${j.id}/close`); void q.reload(); }}>Close</button>}</div>{open === j.id && <Applicants id={j.id} />}</div>))}</div>}</Load></Card>
    </Page>
  );
}

function Applicants({ id }: { id: string }) {
  const { api } = useSession();
  const q = useApi(() => api.get<any[]>(`/jobs/${id}/applications`), [id]);
  const s = useSubmit();
  return <><Status error={s.error} /><Load q={q} empty={<p className="muted">No applicants yet.</p>}>{(rows) => <table><tbody>{rows.map((a) => <tr key={a.id}><td><b>{a.name}</b><div className="muted small">{a.email} · {a.phone}</div><div className="small">{a.message}</div></td><td><Tag>{a.status}</Tag></td><td className="row gap wrap">{(["shortlisted", "rejected", "hired"] as const).map((st) => <button key={st} className="small" disabled={a.status === st} onClick={() => void s.submit(ok(st), (v) => api.post(`/applications/${a.id}/status`, { status: v }), "", () => void q.reload())}>{st}</button>)}</td></tr>)}</tbody></table>}</Load></>;
}

/* ---------- Procurement ---------- */
export function ProcurementPage() {
  const { api, branchId } = useSession();
  const [cat, setCat] = useState(""); const [text, setText] = useState("");
  const list = useApi(() => api.get<Listing[]>(`/procurement/listings?category=${encodeURIComponent(cat)}&q=${encodeURIComponent(text)}`), [cat, text]);
  const orders = useApi(() => api.get<any[]>("/procurement/orders"), []);
  const ings = useApi(() => api.ingredients(), []);
  const [cart, setCart] = useState<Cart>({});
  const [note, setNote] = useState("");
  const [attempt, setAttempt] = useState(() => newId());
  const s = useSubmit();
  const act = useSubmit();
  const [receiving, setReceiving] = useState<string | null>(null);
  const [rows, setRows] = useState<ReceiveRow[]>([]);
  const listings = list.data ?? [];
  return (
    <Page title="Suppliers & equipment" intro="Order from approved vendors. Prices are locked in when you place the order.">
      <Card title="Browse" actions={<><input placeholder="Search" value={text} onChange={(e) => setText(e.target.value)} /><input placeholder="Category" value={cat} onChange={(e) => setCat(e.target.value)} /></>}>
        <Load q={list} empty={<p className="muted">No listings match.</p>}>{(ls) => <table><thead><tr><th>Item</th><th>Vendor</th><th className="num">Price</th><th className="num">Stock</th><th>Qty</th></tr></thead><tbody>{ls.map((l) => <tr key={l.id}><td><b>{l.title}</b><div className="muted small">min {l.min_qty} {l.unit}</div></td><td>{l.vendor}</td><td className="num">{formatMoney(l.price_cents)} / {l.unit}</td><td className="num">{l.stock_qty ?? "∞"}</td><td><input type="number" min={0} style={{ width: 80 }} value={cart[l.id] ?? ""} onChange={(e) => setCart(cartSet(cart, l.id, parseInt(e.target.value, 10)))} /></td></tr>)}</tbody></table>}</Load>
        {cartLines(cart, listings).length > 0 && <div className="grid"><b>Order total {formatMoney(cartTotal(cart, listings))}</b><input placeholder="Note for the vendor" value={note} onChange={(e) => setNote(e.target.value)} />
          <div><button className="primary" disabled={s.busy} onClick={() => void s.submit(poPayload(attempt, note, cart, listings), (p) => api.post("/procurement/orders", p), "Order sent to the vendor.", () => { setCart({}); setNote(""); setAttempt(newId()); void orders.reload(); })}>Place order</button></div></div>}
        <Status error={s.error} done={s.done} />
      </Card>
      <Card title="My orders"><Status error={act.error} /><Load q={orders} empty={<p className="muted">No orders yet.</p>}>{(os) => <div className="grid">{os.map((o) => (
        <div key={o.id} className="card grid"><div className="row gap wrap"><b>{o.vendor}</b><Tag kind={o.status === "delivered" ? "ok" : ""}>{o.status}</Tag><span>{formatMoney(o.total_cents)}</span><span className="muted small">{fmtDateTime(o.created_at)}</span><span className="spacer" />
          {o.status === "requested" && <button className="small" onClick={() => void act.submit(ok(1), () => api.post(`/procurement/orders/${o.id}/cancel`), "", () => void orders.reload())}>Cancel</button>}
          {(o.status === "shipped" || o.status === "delivered") && !o.received && <button className="small" onClick={() => { setReceiving(o.id); setRows(o.lines.map((l: any) => ({ title: l.title, ingredient_id: "", qty: "" }))); }}>Receive</button>}{o.received && <Tag kind="ok">received</Tag>}</div>
          <div className="muted small">{o.lines.map((l: any) => `${l.qty} × ${l.title}`).join(", ")}</div>
          {receiving === o.id && <div className="grid"><span className="muted small">Optionally add the received goods to stock:</span>{rows.map((r, i) => <div key={i} className="row gap wrap"><span style={{ minWidth: 140 }}>{r.title}</span><select value={r.ingredient_id} onChange={(e) => setRows(rows.map((x, k) => (k === i ? { ...x, ingredient_id: e.target.value } : x)))}><option value="">Don't stock</option>{(ings.data ?? []).map((g) => <option key={g.id} value={g.id}>{g.name} ({g.unit})</option>)}</select><input style={{ width: 80 }} placeholder="qty" value={r.qty} onChange={(e) => setRows(rows.map((x, k) => (k === i ? { ...x, qty: e.target.value } : x)))} /></div>)}
            <div className="row gap"><button className="primary" onClick={() => void act.submit(receivePayload(branchId ?? "", rows), (p) => api.post(`/procurement/orders/${o.id}/receive`, p), "", () => { setReceiving(null); void orders.reload(); })}>Confirm received</button><button onClick={() => setReceiving(null)}>Cancel</button></div></div>}</div>))}</div>}</Load></Card>
      <span hidden>{today()}</span>
    </Page>
  );
}
