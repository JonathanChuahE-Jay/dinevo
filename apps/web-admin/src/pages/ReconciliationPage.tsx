import { useRef, useState } from "react";
import { Banner, useAction, useSession } from "@ros/ui";
import { formatMoney } from "@ros/api-client";
import { DataState, short, StatusTag } from "../components";
import { useMerchantNames } from "../hooks";
import { parseGatewayReport, type GatewayReport } from "../lib/reconcile";

interface Summary { matched: number; unmatched: number; amount_mismatch: number }
interface Booked { payment_id: string; provider: string; provider_ref: string; amount_cents: number; merchant_id: string }
interface Flagged { provider: string; provider_ref: string; amount_cents: number; kind: string; status: string }
interface Detail { booked_but_not_reported: Booked[] | null; reported_but_unmatched_or_mismatched: Flagged[] | null }

const SAMPLE = "provider,provider_ref,amount_cents,kind\nstripe,pi_123,2500,charge\nstripe,re_456,500,refund";

export function ReconciliationPage() {
  const { api } = useSession();
  const { label } = useMerchantNames();
  const [date, setDate] = useState(new Date().toISOString().slice(0, 10));
  const [text, setText] = useState("");
  const [parsed, setParsed] = useState<{ reports: GatewayReport[]; errors: string[] } | null>(null);
  const [summary, setSummary] = useState<Summary | null>(null);
  const [detail, setDetail] = useState<Detail | null>(null);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const act = useAction();

  async function loadDetail(d: string) {
    setDetailLoading(true); setDetailError(null);
    try { setDetail(await api.get<Detail>(`/admin/reconcile?date=${encodeURIComponent(d)}`)); }
    catch (e) { setDetailError(e instanceof Error ? e.message : String(e)); }
    finally { setDetailLoading(false); }
  }
  async function upload(f: File | undefined) {
    if (!f) return;
    setText(await f.text()); setParsed(null); setSummary(null);
    if (file.current) file.current.value = "";
  }
  async function submit() {
    const p = parseGatewayReport(text);
    setParsed(p);
    if (p.errors.length || !date) return;
    const r = await act.run(async () => api.post<Summary>("/admin/reconcile", { date, reports: p.reports }));
    if (r) { setSummary(r); await loadDetail(date); }
  }
  const busy = act.busy || detailLoading;
  const booked = detail?.booked_but_not_reported ?? [];
  const flagged = detail?.reported_but_unmatched_or_mismatched ?? [];

  return (
    <>
      <div className="card grid">
        <h3 style={{ margin: 0 }}>Gateway reconciliation</h3>
        <p className="small muted" style={{ margin: 0 }}>Upload the payment provider's settlement report for a day. Each charge is matched to a captured payment by provider reference, each refund to a refund record. Reconciliation only <b>reports</b> differences — it never changes recorded amounts. Investigate discrepancies with the gateway and merchant.</p>
        <div className="admin-form">
          <label>Report date<input type="date" value={date} onChange={(e) => setDate(e.target.value)} /></label>
          <label>Upload file (.csv / .json)<input ref={file} type="file" accept=".csv,.json,text/csv,application/json" onChange={(e) => void upload(e.target.files?.[0])} /></label>
        </div>
        <label>…or paste report (JSON array or CSV with header <code>provider,provider_ref,amount_cents,kind</code>; kind is charge or refund)
          <textarea className="mono" rows={8} value={text} placeholder={SAMPLE} onChange={(e) => { setText(e.target.value); setParsed(null); }} /></label>
        {parsed?.errors.length ? <Banner kind="error"><b>Fix the report before uploading:</b><ul style={{ margin: ".25rem 0 0", paddingLeft: "1.2rem" }}>{parsed.errors.slice(0, 10).map((e, i) => <li key={i}>{e}</li>)}{parsed.errors.length > 10 && <li>…and {parsed.errors.length - 10} more</li>}</ul></Banner> : null}
        {parsed && !parsed.errors.length && !act.error && !summary && <Banner kind="info">{parsed.reports.length} row(s) parsed.</Banner>}
        {act.error && <Banner kind="error">{act.error}</Banner>}
        <div className="row gap wrap">
          <button className="primary" disabled={busy || !text.trim() || !date} onClick={() => void submit()}>{act.busy ? "Reconciling…" : "Reconcile"}</button>
          <button disabled={busy || !date} onClick={() => void loadDetail(date)}>View discrepancies for {date || "date"}</button>
        </div>
        {summary && (
          <div className="admin-stats">
            <div className="admin-stat"><span className="small muted">Matched</span><b>{summary.matched}</b></div>
            <div className="admin-stat"><span className="small muted">Unmatched</span><b>{summary.unmatched}</b></div>
            <div className="admin-stat"><span className="small muted">Amount mismatch</span><b>{summary.amount_mismatch}</b></div>
          </div>
        )}
      </div>

      {(detail || detailLoading || detailError) && (
        <DataState loading={detailLoading} error={detailError} onRetry={() => void loadDetail(date)}>
          <div className="card">
            <h3>Booked but not reported <span className="tag warn">{booked.length}</span></h3>
            <p className="small muted">Online payments we recorded as captured on {date} that no gateway report row has matched. We think we received the money but the provider did not report it — check for a missing report row, a wrong provider reference, or a payment that never settled.</p>
            {booked.length === 0 ? <p className="muted">None — every booked online payment for this day is matched.</p> : (
              <div className="admin-scroll"><table><thead><tr><th>Payment</th><th>Merchant</th><th>Provider</th><th>Provider ref</th><th className="num">Amount</th></tr></thead>
                <tbody>{booked.map((b) => <tr key={b.payment_id}><td className="small">{short(b.payment_id)}</td><td>{label(b.merchant_id)}</td><td>{b.provider}</td><td className="small">{b.provider_ref}</td><td className="num">{formatMoney(b.amount_cents)}</td></tr>)}</tbody></table></div>
            )}
          </div>
          <div className="card">
            <h3>Reported but unmatched or mismatched <span className="tag warn">{flagged.length}</span></h3>
            <p className="small muted"><b>unmatched</b>: the provider reported a transaction we have no matching captured payment/refund for (possible missing booking or wrong reference). <b>amount_mismatch</b>: the reference matches but the amount differs from what we booked. Booked amounts are never altered here — resolve with the provider.</p>
            {flagged.length === 0 ? <p className="muted">None — every reported row for this day is matched.</p> : (
              <div className="admin-scroll"><table><thead><tr><th>Provider</th><th>Provider ref</th><th>Kind</th><th className="num">Reported amount</th><th>Result</th></tr></thead>
                <tbody>{flagged.map((f, i) => <tr key={`${f.provider}-${f.provider_ref}-${f.kind}-${i}`}><td>{f.provider}</td><td className="small">{f.provider_ref}</td><td>{f.kind}</td><td className="num">{formatMoney(f.amount_cents)}</td><td><StatusTag status={f.status} /></td></tr>)}</tbody></table></div>
            )}
          </div>
        </DataState>
      )}
    </>
  );
}
