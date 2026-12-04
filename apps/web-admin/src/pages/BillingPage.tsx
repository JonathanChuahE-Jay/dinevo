import { useMemo, useState } from "react";
import { Banner, useAction, useLoad, useSession } from "@ros/ui";
import { formatMoney } from "@ros/api-client";
import { ConfirmDialog, DataState, StatusTag } from "../components";
import { useMerchantNames } from "../hooks";
import { percentToBps, rewardSumIsBalanced, settlementTotals, validateBillingMonth, validatePayoutRef, validateSettlementRange, type SettlementRow } from "../lib/settlements";

const today = () => new Date().toISOString().slice(0, 10);

export function BillingPage() {
  const { api } = useSession();
  const { label } = useMerchantNames();
  const list = useLoad(() => api.get<SettlementRow[]>("/admin/settlements"), []);
  const rows = list.data ?? [];
  const totals = useMemo(() => settlementTotals(rows), [rows]);
  const [paying, setPaying] = useState<SettlementRow | null>(null);

  return (
    <>
      <div className="admin-cols">
        <InvoiceRun />
        <SettlementRun onDone={() => list.reload()} />
      </div>
      <div className="card">
        <div className="row gap wrap"><h3 style={{ margin: 0 }}>Settlements</h3><span className="spacer" />
          <button onClick={() => void list.reload()} disabled={list.loading}>Refresh</button></div>
        {rows.length > 0 && !rewardSumIsBalanced(rows) && (
          <Banner kind="error"><b>Reward netting check failed.</b> Cross-merchant reward amounts should net to RM0.00 across settlements, but the listed settlements sum to {formatMoney(totals.reward)}. Do not mark payouts as paid until this is investigated (the list shows only the latest 200 settlements, so a partial list can also cause this).</Banner>
        )}
        <DataState loading={list.loading && !list.data} error={list.error} empty={rows.length === 0} emptyText="No settlements yet. Run settlements for a period above." onRetry={() => void list.reload()}>
          <div className="admin-scroll">
            <table><thead><tr><th>Merchant</th><th>Period</th><th className="num">Gross online</th><th className="num">Refunds</th><th className="num">Other online</th><th className="num">Reward net</th><th className="num">Commission</th><th className="num">Subscription</th><th className="num">Net payout</th><th>Status</th><th /></tr></thead>
              <tbody>{rows.map((s) => (
                <tr key={s.id}><td>{label(s.merchant_id)}</td><td className="small">{s.period_start} → {s.period_end}</td>
                  <td className="num">{formatMoney(s.gross_online_cents)}</td><td className="num">{formatMoney(s.refunds_cents)}</td><td className="num">{formatMoney(s.other_online_cents)}</td>
                  <td className="num">{formatMoney(s.reward_net_cents)}</td><td className="num">{formatMoney(s.commission_cents)}</td><td className="num">{formatMoney(s.subscription_cents)}</td>
                  <td className="num"><b>{formatMoney(s.net_payout_cents)}</b></td>
                  <td><StatusTag status={s.status} />{s.status === "paid" && s.payout_ref && <div className="small muted">{s.payout_ref}</div>}</td>
                  <td className="right">{s.status !== "paid" && <button className="primary" onClick={() => setPaying(s)}>Mark paid</button>}</td></tr>
              ))}</tbody>
              <tfoot><tr><td colSpan={2}>Totals ({totals.count})</td>
                <td className="num">{formatMoney(totals.gross)}</td><td className="num">{formatMoney(totals.refunds)}</td><td className="num">{formatMoney(totals.other)}</td>
                <td className="num">{formatMoney(totals.reward)}</td><td className="num">{formatMoney(totals.commission)}</td><td className="num">{formatMoney(totals.subscription)}</td>
                <td className="num">{formatMoney(totals.net)}</td><td colSpan={2} /></tr></tfoot></table>
          </div>
        </DataState>
      </div>
      {paying && <PayDialog s={paying} merchant={label(paying.merchant_id)} onClose={() => setPaying(null)} onDone={async () => { setPaying(null); await list.reload(); }} />}
    </>
  );
}

function InvoiceRun() {
  const { api } = useSession();
  const [month, setMonth] = useState(new Date().toISOString().slice(0, 7));
  const [tax, setTax] = useState("8");
  const [confirm, setConfirm] = useState(false);
  const [result, setResult] = useState("");
  const act = useAction();
  const taxBps = percentToBps(tax, 2500);
  const err = validateBillingMonth(month) ?? (taxBps === null ? "Tax must be 0–25% (up to 2 decimals)." : null);
  async function run() {
    if (taxBps === null) return;
    const n = await act.run(async () => { const r = await api.post<{ invoices_created: number }>("/admin/billing/run", { month, tax_bps: taxBps }); return r.invoices_created; });
    if (n !== undefined) { setResult(`${n} invoice(s) created for ${month}.`); setConfirm(false); }
  }
  return (
    <div className="card grid">
      <h3 style={{ margin: 0 }}>Run subscription invoices</h3>
      <p className="small muted" style={{ margin: 0 }}>Generates monthly plan + add-on invoices for all active merchants.</p>
      <div className="admin-form">
        <label>Month<input type="month" value={month} onChange={(e) => setMonth(e.target.value)} /></label>
        <label>Tax % (SST)<input inputMode="decimal" value={tax} onChange={(e) => setTax(e.target.value)} /></label>
      </div>
      {err && <Banner kind="warn">{err}</Banner>}
      {result && <Banner kind="ok">{result}</Banner>}
      {act.error && !confirm && <Banner kind="error">{act.error}</Banner>}
      <div><button className="primary" disabled={!!err || act.busy} onClick={() => { setResult(""); setConfirm(true); }}>Run invoices…</button></div>
      {confirm && <ConfirmDialog title="Run invoices?" message={<>Create invoices for <b>{month}</b> with {tax}% tax? This books revenue for every active merchant.</>} confirmLabel="Run invoices"
        busy={act.busy} error={act.error} onConfirm={() => void run()} onCancel={() => { setConfirm(false); act.setError(null); }} />}
    </div>
  );
}

function SettlementRun({ onDone }: { onDone: () => Promise<void> }) {
  const { api } = useSession();
  const [from, setFrom] = useState(today());
  const [to, setTo] = useState(today());
  const [confirm, setConfirm] = useState(false);
  const [result, setResult] = useState("");
  const act = useAction();
  const err = validateSettlementRange(from, to);
  async function run() {
    const n = await act.run(async () => { const r = await api.post<{ settlements_created: number }>("/admin/settlements/run", { from, to }); await onDone(); return r.settlements_created; });
    if (n !== undefined) { setResult(`${n} settlement(s) created for ${from} → ${to}.`); setConfirm(false); }
  }
  return (
    <div className="card grid">
      <h3 style={{ margin: 0 }}>Run settlements</h3>
      <p className="small muted" style={{ margin: 0 }}>Computes merchant payouts for online sales in the period (max 93 days).</p>
      <div className="admin-form">
        <label>From<input type="date" value={from} onChange={(e) => setFrom(e.target.value)} /></label>
        <label>To<input type="date" value={to} onChange={(e) => setTo(e.target.value)} /></label>
      </div>
      {err && <Banner kind="warn">{err}</Banner>}
      {result && <Banner kind="ok">{result}</Banner>}
      {act.error && !confirm && <Banner kind="error">{act.error}</Banner>}
      <div><button className="primary" disabled={!!err || act.busy} onClick={() => { setResult(""); setConfirm(true); }}>Run settlements…</button></div>
      {confirm && <ConfirmDialog title="Run settlements?" message={<>Create settlements for <b>{from}</b> to <b>{to}</b>? Commissions and reward netting in this period will be locked into the settlements.</>} confirmLabel="Run settlements"
        busy={act.busy} error={act.error} onConfirm={() => void run()} onCancel={() => { setConfirm(false); act.setError(null); }} />}
    </div>
  );
}

function PayDialog({ s, merchant, onClose, onDone }: { s: SettlementRow; merchant: string; onClose: () => void; onDone: () => Promise<void> }) {
  const { api } = useSession();
  const [ref, setRef] = useState("");
  const act = useAction();
  const err = validatePayoutRef(ref);
  async function pay() {
    const ok = await act.run(async () => { await api.post(`/admin/settlements/${s.id}/paid`, { payout_ref: ref.trim() }); return true; });
    if (ok) await onDone();
  }
  return (
    <ConfirmDialog title="Mark settlement as paid" confirmLabel="Mark paid" busy={act.busy} disabled={!!err} error={act.error}
      message={<>Confirm that <b>{formatMoney(s.net_payout_cents)}</b> was transferred to <b>{merchant}</b> for {s.period_start} → {s.period_end}. This cannot be undone.
        <label style={{ marginTop: ".5rem" }}>Bank transfer reference (required)<input value={ref} onChange={(e) => setRef(e.target.value)} autoFocus /></label></>}
      onConfirm={() => void pay()} onCancel={onClose} />
  );
}
