import { useState } from "react";
import { formatMoney, today } from "@ros/api-client";
import { Banner, useSession } from "@ros/ui";
import { Card, Load, Page, Secret, Status, Tag, useApi, useSubmit } from "../../components/kit";
import { EINVOICE_ERRORS } from "../../lib/errors";
import { fmtDateTime, titleCase } from "../../lib/format";
import { API_SCOPES, EINVOICE_STATUS, SUPPORT_KINDS, WEBHOOK_EVENTS, apiKeyPayload, buyerPayload, consolidateDayPayload, einvoiceSettingsPayload, submitResultText, supportPayload, webhookPayload, type EinvoiceForm } from "../../lib/payloads";
import { moduleLabel } from "../../lib/errors";
import { ok } from "../../lib/result";

export function BillingPage() {
  const { api, can } = useSession();
  const b = useApi(() => api.get<any>("/billing"), []);
  const inv = useApi(() => api.get<any[]>("/billing/invoices"), []);
  const stl = useApi(() => api.get<any[]>("/billing/settlements"), []);
  const com = useApi(() => api.get<any[]>("/billing/commissions"), []);
  return (
    <Page title="Plan & billing" intro="Your subscription, invoices and what we owe you for online payments.">
      <Card title="Your plan"><Load q={b}>{(d) => <>
        <div className="row gap wrap"><span>Plan <b>{titleCase(d.entitlements.plan)}</b></span><span>Branches {d.usage.branches}/{d.entitlements.max_branches}</span><span>Staff {d.usage.staff}/{d.entitlements.max_staff}</span><span>Online-order commission {d.entitlements.commission_bps / 100}%</span></div>
        <div className="chips">{[...new Set<string>(d.entitlements.modules)].map((m) => <Tag key={m} kind="ok">{moduleLabel(m)}</Tag>)}</div>
        <p className="muted small">Need another feature? Ask your platform admin to enable the add-on.</p></>}</Load></Card>
      <Card title="Invoices"><Load q={inv} empty={<p className="muted">No invoices yet.</p>}>{(rows) => <table><thead><tr><th>No.</th><th>Period</th><th className="num">Subtotal</th><th className="num">Tax</th><th className="num">Total</th><th>Status</th></tr></thead><tbody>{rows.map((i) => <tr key={i.id}><td>{i.number}</td><td>{i.period_start} → {i.period_end}</td><td className="num">{formatMoney(i.subtotal_cents)}</td><td className="num">{formatMoney(i.tax_cents)}</td><td className="num">{formatMoney(i.total_cents)}</td><td><Tag kind={i.status === "paid" ? "ok" : "warn"}>{i.status}</Tag></td></tr>)}</tbody></table>}</Load></Card>
      {can("finance.view") && <>
        <Card title="Settlements (online payouts)"><Load q={stl} empty={<p className="muted">No settlements yet.</p>}>{(rows) => <table><thead><tr><th>Period</th><th className="num">Online sales</th><th className="num">Refunds</th><th className="num">Other online</th><th className="num">Rewards</th><th className="num">Commission</th><th className="num">Subscription</th><th className="num">Net payout</th><th>Status</th></tr></thead><tbody>{rows.map((s) => <tr key={s.id}><td>{s.period_start}{s.period_end !== s.period_start ? ` → ${s.period_end}` : ""}</td><td className="num">{formatMoney(s.gross_online_cents)}</td><td className="num">{formatMoney(-s.refunds_cents)}</td><td className="num">{formatMoney(s.other_online_cents)}</td><td className="num">{formatMoney(s.reward_net_cents)}</td><td className="num">{formatMoney(-s.commission_cents)}</td><td className="num">{formatMoney(-s.subscription_cents)}</td><td className="num"><b>{formatMoney(s.net_payout_cents)}</b></td><td><Tag kind={s.status === "paid" ? "ok" : "warn"}>{s.status}</Tag>{s.payout_ref && <div className="muted small">{s.payout_ref}</div>}</td></tr>)}</tbody></table>}</Load></Card>
        <Card title="Commissions"><Load q={com} empty={<p className="muted">No commissions — counter sales are commission-free.</p>}>{(rows) => <table><thead><tr><th>Order</th><th className="num">Base</th><th className="num">Rate</th><th className="num">Commission</th><th className="num">Reversed</th><th>Settled</th></tr></thead><tbody>{rows.map((c) => <tr key={c.order_id}><td className="small">{String(c.order_id).slice(0, 8)}</td><td className="num">{formatMoney(c.base_cents)}</td><td className="num">{c.rate_bps / 100}%</td><td className="num">{formatMoney(c.commission_cents)}</td><td className="num">{formatMoney(c.reversed_cents)}</td><td>{c.settled ? "yes" : "no"}</td></tr>)}</tbody></table>}</Load></Card></>}
    </Page>
  );
}

export function EInvoicePage() {
  const { api } = useSession();
  const st = useApi(() => api.get<EinvoiceForm>("/einvoice/settings"), []);
  const docs = useApi(() => api.get<any[]>("/einvoice/documents"), []);
  return (
    <Page title="e-Invoice (LHDN MyInvois)" intro="Prepare e-invoices from completed orders. Submission needs LHDN credentials and a signing certificate to be set up by the platform.">
      <Banner kind="warn">Whether and when you must issue e-invoices depends on your turnover and LHDN's current rules — confirm with your accountant. Documents stay <b>Pending</b> until they are actually submitted.</Banner>
      <Load q={st}>{(d) => <Settings initial={d} />}</Load>
      <Actions onDone={docs.reload} />
      <Card title="Documents"><Load q={docs} empty={<p className="muted">No documents yet.</p>}>{(rows) => <table><thead><tr><th>No.</th><th>Type</th><th>Buyer</th><th className="num">Total</th><th>Status</th><th>Note</th></tr></thead><tbody>{rows.map((r) => { const s = EINVOICE_STATUS[r.status] ?? { label: r.status, kind: "" as const }; return <tr key={r.id}><td>{r.number}</td><td>{r.kind}</td><td>{r.buyer_name}</td><td className="num">{formatMoney(r.total_cents)}</td><td><Tag kind={s.kind}>{s.label}</Tag></td><td className="small muted">{r.error || (r.validation_url ? `LHDN id ${r.validation_url}` : "")}</td></tr>; })}</tbody></table>}</Load></Card>
    </Page>
  );
}

function Settings({ initial }: { initial: EinvoiceForm }) {
  const { api } = useSession();
  const [f, setF] = useState<EinvoiceForm>(initial);
  const s = useSubmit(EINVOICE_ERRORS);
  const t = (k: keyof EinvoiceForm, label: string) => <label key={k}>{label}<input value={String(f[k] ?? "")} onChange={(e) => setF({ ...f, [k]: e.target.value })} /></label>;
  return (
    <Card title="Business details">
      <form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(einvoiceSettingsPayload(f), (p) => api.put("/einvoice/settings", p)); }}>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.enabled} onChange={(e) => setF({ ...f, enabled: e.target.checked })} style={{ minHeight: 0 }} /> Enable e-invoicing</label>
        <div className="form">{t("legal_name", "Legal name")}{t("tin", "TIN")}{t("brn", "Business registration no.")}{t("msic_code", "MSIC code")}{t("sst_registration", "SST registration")}</div>
        <label>Registered address<input value={f.address} onChange={(e) => setF({ ...f, address: e.target.value })} /></label>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.consolidated_b2c} onChange={(e) => setF({ ...f, consolidated_b2c: e.target.checked })} style={{ minHeight: 0 }} /> Allow one consolidated e-invoice per day for general-public receipts</label>
        <Status error={s.error} done={s.done} /><div><button className="primary" disabled={s.busy}>Save</button></div>
      </form>
    </Card>
  );
}

function Actions({ onDone }: { onDone: () => void }) {
  const { api } = useSession();
  const [oid, setOid] = useState(""); const [buyer, setBuyer] = useState({ buyer_name: "", buyer_tin: "", buyer_brn: "", buyer_address: "" });
  const [day, setDay] = useState("");
  const a = useSubmit(EINVOICE_ERRORS); const b = useSubmit(EINVOICE_ERRORS); const c = useSubmit(EINVOICE_ERRORS);
  return (
    <Card title="Create & submit">
      <form className="form" onSubmit={(e) => { e.preventDefault(); const p = buyerPayload(buyer); void a.submit(oid.trim() ? p : { ok: false, error: "Enter the order id." }, (v) => api.post(`/einvoice/orders/${oid.trim()}`, v), "e-Invoice prepared (pending).", onDone); }}>
        <label>Order id<input value={oid} onChange={(e) => setOid(e.target.value)} placeholder="completed order id" /></label><label>Buyer name<input value={buyer.buyer_name} onChange={(e) => setBuyer({ ...buyer, buyer_name: e.target.value })} /></label><label>Buyer TIN<input value={buyer.buyer_tin} onChange={(e) => setBuyer({ ...buyer, buyer_tin: e.target.value })} /></label><label>Buyer BRN<input value={buyer.buyer_brn} onChange={(e) => setBuyer({ ...buyer, buyer_brn: e.target.value })} /></label><button disabled={a.busy}>Invoice an order</button></form><Status error={a.error} done={a.done} />
      <form className="form" onSubmit={(e) => { e.preventDefault(); void b.submit(consolidateDayPayload(day, today()), (p) => api.post("/einvoice/consolidate", p), "Consolidated e-Invoice prepared (pending).", onDone); }}><label>Consolidate day<input type="date" value={day} onChange={(e) => setDay(e.target.value)} /></label><button disabled={b.busy}>Consolidate receipts</button></form><Status error={b.error} done={b.done} />
      <div><button className="primary" disabled={c.busy} onClick={() => void c.submit(ok(1), () => api.post<any>("/einvoice/submit"), "", (r) => { c.setDone(submitResultText(r)); onDone(); })}>Submit pending documents</button></div><Status error={c.error} done={c.done} />
    </Card>
  );
}

export function IntegrationsPage() {
  const { api } = useSession();
  const keys = useApi(() => api.get<any[]>("/integrations/api-keys"), []);
  const hooks = useApi(() => api.get<any[]>("/integrations/webhooks"), []);
  const [name, setName] = useState(""); const [scopes, setScopes] = useState<string[]>(["read"]);
  const [url, setUrl] = useState(""); const [events, setEvents] = useState<string[]>(["order.paid"]);
  const k = useSubmit(); const w = useSubmit();
  const [secret, setSecret] = useState<{ note: string; value: string } | null>(null);
  const [open, setOpen] = useState<string | null>(null);
  return (
    <Page title="Integrations" intro="Connect your accounting system or other tools. Keys are read-only.">
      {secret && <Secret value={secret.value} note={secret.note} onClose={() => setSecret(null)} />}
      <Card title="API keys">
        <form className="form" onSubmit={(e) => { e.preventDefault(); void k.submit(apiKeyPayload(name, scopes), (p) => api.post<any>("/integrations/api-keys", p), "", (r) => { setSecret({ note: "Copy this API key now — it cannot be shown again.", value: r.key }); setName(""); void keys.reload(); }); }}>
          <label>Name<input value={name} onChange={(e) => setName(e.target.value)} placeholder="Accounting sync" /></label><div className="chips">{API_SCOPES.map(([s, l]) => <label key={s}><input type="checkbox" checked={scopes.includes(s)} onChange={(e) => setScopes(e.target.checked ? [...scopes, s] : scopes.filter((x) => x !== s))} />{l}</label>)}</div><button className="primary" disabled={k.busy}>Create key</button></form><Status error={k.error} />
        <Load q={keys} empty={<p className="muted">No keys yet. Use <code>Authorization: Bearer ros_…</code> with <code>GET /v1/api/orders</code> or <code>/v1/api/menu</code>.</p>}>{(rows) => <table><tbody>{rows.map((x) => <tr key={x.id}><td><b>{x.name}</b> <code>{x.prefix}…</code></td><td>{x.scopes.join(", ")}</td><td>{x.last_used_at ? `used ${fmtDateTime(x.last_used_at)}` : "never used"}</td><td>{x.active ? <button className="small" onClick={async () => { if (confirm("Revoke this key? Anything using it stops working immediately.")) { await api.del(`/integrations/api-keys/${x.id}`); void keys.reload(); } }}>Revoke</button> : <Tag>revoked</Tag>}</td></tr>)}</tbody></table>}</Load>
      </Card>
      <Card title="Webhooks">
        <form className="form" onSubmit={(e) => { e.preventDefault(); void w.submit(webhookPayload(url, events), (p) => api.post<any>("/integrations/webhooks", p), "", (r) => { setSecret({ note: "Copy this signing secret now. Verify each delivery with HMAC-SHA256 of the raw body against the X-ROS-Signature header.", value: r.secret }); setUrl(""); void hooks.reload(); }); }}>
          <label>HTTPS URL<input value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://example.com/hook" /></label><div className="chips">{WEBHOOK_EVENTS.map((ev) => <label key={ev}><input type="checkbox" checked={events.includes(ev)} onChange={(e) => setEvents(e.target.checked ? [...events, ev] : events.filter((x) => x !== ev))} />{ev}</label>)}</div><button className="primary" disabled={w.busy}>Add webhook</button></form><Status error={w.error} />
        <Load q={hooks} empty={<p className="muted">No webhooks yet.</p>}>{(rows) => <div className="grid">{rows.map((h) => <div key={h.id} className="card grid"><div className="row gap wrap"><code>{h.url}</code><span className="muted">{h.events.join(", ")}</span><span className="spacer" /><button className="small" onClick={() => setOpen(open === h.id ? null : h.id)}>Deliveries</button><button className="small" onClick={async () => { if (confirm("Delete this webhook?")) { await api.del(`/integrations/webhooks/${h.id}`); void hooks.reload(); } }}>Delete</button></div>{open === h.id && <Deliveries id={h.id} />}</div>)}</div>}</Load>
      </Card>
      <Support />
    </Page>
  );
}

function Deliveries({ id }: { id: string }) {
  const { api } = useSession();
  const q = useApi(() => api.get<any[]>(`/integrations/webhooks/${id}/deliveries`), [id]);
  return <Load q={q} empty={<p className="muted">Nothing delivered yet.</p>}>{(rows) => <table><tbody>{rows.map((d) => <tr key={d.id}><td>{d.event}</td><td><Tag kind={d.status === "delivered" ? "ok" : d.status === "failed" ? "err" : "warn"}>{d.status}</Tag></td><td>{d.attempts} tries</td><td className="muted small">{d.last_error}</td><td>{fmtDateTime(d.created_at)}</td></tr>)}</tbody></table>}</Load>;
}

function Support() {
  const { api } = useSession();
  const [f, setF] = useState({ kind: "support", subject: "", body: "", order_id: "" });
  const s = useSubmit();
  return (
    <Card title="Contact platform support">
      <form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(supportPayload(f), (p) => api.post("/support/cases", p), "Sent — we'll get back to you.", () => setF({ ...f, subject: "", body: "", order_id: "" })); }}>
        <div className="form"><label>Topic<select value={f.kind} onChange={(e) => setF({ ...f, kind: e.target.value })}>{SUPPORT_KINDS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select></label><label>Subject<input value={f.subject} onChange={(e) => setF({ ...f, subject: e.target.value })} /></label><label>Order id (optional)<input value={f.order_id} onChange={(e) => setF({ ...f, order_id: e.target.value })} /></label></div>
        <label>Details<textarea rows={3} value={f.body} onChange={(e) => setF({ ...f, body: e.target.value })} /></label><Status error={s.error} done={s.done} /><div><button className="primary" disabled={s.busy}>Send</button></div>
      </form>
    </Card>
  );
}
