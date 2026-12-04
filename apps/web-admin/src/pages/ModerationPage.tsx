import { useState } from "react";
import { Icon, Banner, useAction, useLoad, useSession } from "@ros/ui";
import { ConfirmDialog, DataState, short, StatusTag } from "../components";
import { useMerchantNames } from "../hooks";
import { isUuid, validateReason, validateResolution, type CaseStatus } from "../lib/moderation";

interface Case { id: string; merchant_id: string | null; kind: string; subject: string; body: string; order_id: string | null; status: string; resolution: string; created_at: string }
interface Review { id: string; merchant_id: string; rating: number; body: string; status: string; created_at: string }
type ReviewAction = "hide" | "publish" | "dismiss_flag";

export function ModerationPage() {
  return (<><Cases /><Reviews /><CustomerStatus /></>);
}

function Cases() {
  const { api } = useSession();
  const { label } = useMerchantNames();
  const [filter, setFilter] = useState("open");
  const list = useLoad(() => api.get<Case[]>(`/admin/support/cases?status=${encodeURIComponent(filter)}`), [filter]);
  const [target, setTarget] = useState<Case | null>(null);
  return (
    <div className="card">
      <div className="row gap wrap"><h3 style={{ margin: 0 }}>Support cases</h3><span className="spacer" />
        <label className="row gap">Status<select value={filter} onChange={(e) => setFilter(e.target.value)}>
          <option value="">All</option><option value="open">Open</option><option value="in_progress">In progress</option><option value="resolved">Resolved</option><option value="rejected">Rejected</option></select></label>
        <button onClick={() => void list.reload()} disabled={list.loading}>Refresh</button></div>
      <DataState loading={list.loading && !list.data} error={list.error} empty={list.data?.length === 0} emptyText="No support cases match this filter." onRetry={() => void list.reload()}>
        <div className="admin-scroll"><table><thead><tr><th>Opened</th><th>Kind</th><th>Subject</th><th>Merchant</th><th>Status</th><th>Resolution</th><th /></tr></thead>
          <tbody>{list.data?.map((c) => (
            <tr key={c.id}><td className="small">{new Date(c.created_at).toLocaleString()}</td><td>{c.kind}</td>
              <td><b>{c.subject}</b><div className="small muted" style={{ whiteSpace: "pre-wrap" }}>{c.body}</div>{c.order_id && <div className="small muted">order {short(c.order_id)}</div>}</td>
              <td>{label(c.merchant_id)}</td><td><StatusTag status={c.status} /></td><td className="small">{c.resolution}</td>
              <td className="right">{(c.status === "open" || c.status === "in_progress") && <button onClick={() => setTarget(c)}>Respond</button>}</td></tr>
          ))}</tbody></table></div>
      </DataState>
      {target && <CaseDialog c={target} onClose={() => setTarget(null)} onDone={async () => { setTarget(null); await list.reload(); }} />}
    </div>
  );
}

function CaseDialog({ c, onClose, onDone }: { c: Case; onClose: () => void; onDone: () => Promise<void> }) {
  const { api } = useSession();
  const [status, setStatus] = useState<CaseStatus>("in_progress");
  const [resolution, setResolution] = useState(c.resolution ?? "");
  const act = useAction();
  const err = validateResolution(status, resolution);
  const final = status !== "in_progress";
  async function submit() {
    const ok = await act.run(async () => { await api.post(`/admin/support/cases/${c.id}/resolve`, { status, resolution: resolution.trim() }); return true; });
    if (ok) await onDone();
  }
  return (
    <ConfirmDialog title={`Case: ${c.subject}`} confirmLabel={final ? (status === "resolved" ? "Resolve case" : "Reject case") : "Mark in progress"} danger={status === "rejected"}
      busy={act.busy} disabled={!!err} error={act.error}
      message={<div className="grid">
        <label>Outcome<select value={status} onChange={(e) => setStatus(e.target.value as CaseStatus)}><option value="in_progress">In progress</option><option value="resolved">Resolved</option><option value="rejected">Rejected</option></select></label>
        <label>Resolution note{final ? " (required)" : ""}<textarea rows={4} value={resolution} onChange={(e) => setResolution(e.target.value)} /></label>
        {err && <span className="small muted">{err}</span>}
        {final && <span className="small muted">Resolved and rejected cases are closed and can no longer be edited here.</span>}</div>}
      onConfirm={() => void submit()} onCancel={onClose} />
  );
}

function Reviews() {
  const { api } = useSession();
  const { label } = useMerchantNames();
  const list = useLoad(() => api.get<Review[]>("/admin/flagged-reviews"), []);
  const [target, setTarget] = useState<{ r: Review; action: ReviewAction } | null>(null);
  return (
    <div className="card">
      <div className="row gap wrap"><h3 style={{ margin: 0 }}>Flagged reviews</h3><span className="spacer" /><button onClick={() => void list.reload()} disabled={list.loading}>Refresh</button></div>
      <p className="small muted">Hide removes the review from public view, Publish makes it visible, Dismiss flag keeps its current visibility and clears the flag.</p>
      <DataState loading={list.loading && !list.data} error={list.error} empty={list.data?.length === 0} emptyText="No flagged reviews." onRetry={() => void list.reload()}>
        <div className="admin-scroll"><table><thead><tr><th>Posted</th><th>Merchant</th><th>Rating</th><th>Review</th><th>Status</th><th /></tr></thead>
          <tbody>{list.data?.map((r) => (
            <tr key={r.id}><td className="small">{new Date(r.created_at).toLocaleString()}</td><td>{label(r.merchant_id)}</td><td><span className="review-rating" role="img" aria-label={`${r.rating} out of 5 stars`}>{Array.from({ length: 5 }, (_, i) => <span key={i} className={i < r.rating ? "filled" : ""}><Icon name="star" size={16} /></span>)}</span></td>
              <td style={{ whiteSpace: "pre-wrap" }}>{r.body}</td><td><StatusTag status={r.status} /></td>
              <td className="right"><div className="row gap wrap" style={{ justifyContent: "flex-end" }}>
                {r.status !== "hidden" && <button className="danger" onClick={() => setTarget({ r, action: "hide" })}>Hide</button>}
                {r.status !== "published" && <button onClick={() => setTarget({ r, action: "publish" })}>Publish</button>}
                <button onClick={() => setTarget({ r, action: "dismiss_flag" })}>Dismiss flag</button></div></td></tr>
          ))}</tbody></table></div>
      </DataState>
      {target && <ReviewDialog {...target} onClose={() => setTarget(null)} onDone={async () => { setTarget(null); await list.reload(); }} />}
    </div>
  );
}

function ReviewDialog({ r, action, onClose, onDone }: { r: Review; action: ReviewAction; onClose: () => void; onDone: () => Promise<void> }) {
  const { api } = useSession();
  const act = useAction();
  async function submit(reason: string) {
    const ok = await act.run(async () => { await api.post(`/admin/reviews/${r.id}/moderate`, { action, reason }); return true; });
    if (ok) await onDone();
  }
  const verb = action === "hide" ? "Hide review" : action === "publish" ? "Publish review" : "Dismiss flag";
  return <ConfirmDialog title={verb} message={<><p style={{ marginTop: 0 }}>“{r.body.slice(0, 200)}{r.body.length > 200 ? "…" : ""}”</p><p className="small muted">The reason is recorded in the audit log.</p></>} reasonLabel="Reason (required)" confirmLabel={verb} danger={action === "hide"}
    busy={act.busy} error={act.error} onConfirm={(reason) => void submit(reason)} onCancel={onClose} />;
}

function CustomerStatus() {
  const { api } = useSession();
  const [id, setId] = useState(""); const [status, setStatus] = useState<"active" | "disabled">("disabled"); const [reason, setReason] = useState("");
  const [confirm, setConfirm] = useState(false); const [done, setDone] = useState("");
  const act = useAction();
  const err = !isUuid(id) ? "Enter the customer's full ID (UUID)." : validateReason(reason);
  async function submit() {
    const ok = await act.run(async () => { await api.post(`/admin/customers/${id.trim()}/status`, { status, reason: reason.trim() }); return true; });
    if (ok) { setConfirm(false); setDone(`Customer ${short(id.trim())} is now ${status}.`); setReason(""); }
  }
  return (
    <div className="card grid">
      <h3 style={{ margin: 0 }}>Customer suspension</h3>
      <p className="small muted" style={{ margin: 0 }}>Disabling a customer signs them out and blocks login. Reactivate with status “active”. Deleted accounts cannot be changed.</p>
      <div className="admin-form">
        <label>Customer ID<input value={id} onChange={(e) => { setId(e.target.value); setDone(""); }} placeholder="00000000-0000-0000-0000-000000000000" /></label>
        <label>New status<select value={status} onChange={(e) => setStatus(e.target.value as typeof status)}><option value="disabled">disabled</option><option value="active">active</option></select></label>
        <label>Reason<input value={reason} onChange={(e) => setReason(e.target.value)} /></label>
      </div>
      {(id || reason) && err && <Banner kind="warn">{err}</Banner>}
      {done && <Banner kind="ok">{done}</Banner>}
      {act.error && !confirm && <Banner kind="error">{act.error}</Banner>}
      <div><button className={status === "disabled" ? "danger" : "primary"} disabled={!!err || act.busy} onClick={() => setConfirm(true)}>{status === "disabled" ? "Disable customer…" : "Reactivate customer…"}</button></div>
      {confirm && <ConfirmDialog title={status === "disabled" ? "Disable customer?" : "Reactivate customer?"} message={<>Set customer <b>{id.trim()}</b> to <b>{status}</b>?</>} confirmLabel="Confirm" danger={status === "disabled"}
        busy={act.busy} error={act.error} onConfirm={() => void submit()} onCancel={() => { setConfirm(false); act.setError(null); }} />}
    </div>
  );
}
