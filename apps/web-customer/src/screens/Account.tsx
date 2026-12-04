import { useState, type FormEvent } from "react";
import { formatMoney } from "@ros/api-client";
import { api, retryAnon, getQ } from "../lib/api";
import { useAuth } from "../lib/auth";
import { useAction, useQuery } from "../lib/hooks";
import { CHANNELS, CHANNEL_INFO, PURPOSES, PURPOSE_INFO, effectiveConsent, withConsent, type ConsentRow } from "../lib/consent";
import { formatDate, formatDateTime } from "../lib/format";
import { navigate, useBack } from "../lib/useRoute";
import type { Job } from "../lib/types";
import { Badge } from "../components/Badge";
import { useToast } from "../components/Toast";
import { BackBar, Empty, Field, LoginPrompt, Notice, QueryState, Section, StarInput } from "../components/ui";

/** Hub for the "Me" tab. */
export function MeScreen() {
  const { user, requireAuth, logout } = useAuth();
  const unread = useQuery<{ unread: number }[]>(() => api.get("/customer/conversations"), [], { auth: true });
  const n = (unread.data ?? []).reduce((a, c) => a + (c.unread ?? 0), 0);
  const items: [string, () => void, string?][] = [
    ["Allergy & diet profile", () => navigate({ name: "profile" })],
    ["Messages", () => navigate({ name: "messages" }), n ? `${n} new` : undefined],
    ["My orders & reviews", () => navigate({ name: "orders" })],
    ["My events (catering)", () => navigate({ name: "catering" })],
    ["Jobs", () => navigate({ name: "jobs" })],
    ["Privacy & data", () => navigate({ name: "privacy" })],
  ];
  return (
    <div className="grid me">
      <h1>Me</h1>
      {user ? <div className="card"><strong>{user.name || "Welcome"}</strong><div className="muted">{user.email || user.phone}</div></div>
        : <LoginPrompt what="your account" onLogin={() => void requireAuth().catch(() => {})} />}
      {items.map(([label, go, badge]) => <button key={label} className="card list-row" onClick={go}><strong>{label}</strong>{badge && <Badge tone="blue">{badge}</Badge>}</button>)}
      {user && <button onClick={logout}>Log out</button>}
    </div>
  );
}

interface OrderRow { id: string; merchant_id: string; total_cents: number; status: string; created_at: string }

/** Past orders come from the data export (the only customer-wide order list the API offers). */
export function OrdersScreen({ reviewFor }: { reviewFor?: string }) {
  const back = useBack({ name: "me" });
  const { user, requireAuth } = useAuth();
  const q = useQuery<{ orders: OrderRow[] }>(() => api.get("/customer/export"), [], { auth: true });
  const [open, setOpen] = useState<string | null>(reviewFor ?? null);
  const orders = (q.data?.orders ?? []).filter((o) => o.status !== "draft").sort((a, b) => b.created_at.localeCompare(a.created_at));
  return (
    <div className="grid">
      <BackBar title="My orders" onBack={back} />
      {!user ? <LoginPrompt what="your orders" onLogin={() => void requireAuth().catch(() => {})} /> : <>
        <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
        {!q.loading && !q.error && (orders.length === 0 ? <Empty title="No orders yet">Orders linked to your account (ask the cashier to scan your loyalty account) appear here.</Empty> : orders.map((o) => (
          <div key={o.id} className="card grid">
            <div className="row"><strong>{formatMoney(o.total_cents)}</strong><span className="spacer" /><Badge tone={o.status === "completed" ? "green" : "neutral"}>{o.status}</Badge></div>
            <span className="muted small">{formatDateTime(o.created_at)}</span>
            {o.status === "completed" && (open === o.id ? <ReviewForm orderId={o.id} onDone={() => setOpen(null)} /> : <button onClick={() => setOpen(o.id)}>Leave a review</button>)}
          </div>)))}
      </>}
    </div>
  );
}

export function ReviewForm({ orderId, onDone }: { orderId: string; onDone: () => void }) {
  const [rating, setRating] = useState(0);
  const [body, setBody] = useState("");
  const { guard } = useAuth();
  const { busy, error, run } = useAction();
  const toast = useToast();
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!rating) return;
    const r = await run(() => guard(() => api.post("/customer/reviews", { order_id: orderId, rating, body })));
    if (r) { toast.show("Thanks for your review"); onDone(); }
  }
  return (
    <form className="grid" onSubmit={submit}>
      <StarInput value={rating} onChange={setRating} />
      <textarea rows={3} value={body} onChange={(e) => setBody(e.target.value)} maxLength={2000} placeholder="How was it?" aria-label="Review" />
      {error && <Notice kind="error">{error}</Notice>}
      <div className="row gap"><button className="primary" disabled={busy || !rating}>Submit review</button><button type="button" onClick={onDone}>Cancel</button></div>
    </form>
  );
}

export function ReviewScreen({ orderId }: { orderId?: string }) {
  const back = useBack({ name: "orders" });
  return (
    <div className="grid">
      <BackBar title="Leave a review" onBack={back} />
      {orderId ? <ReviewForm orderId={orderId} onDone={() => navigate({ name: "orders" })} /> : <Empty title="Choose an order to review"><button onClick={() => navigate({ name: "orders" })}>My orders</button></Empty>}
    </div>
  );
}

export function PrivacyScreen() {
  const back = useBack({ name: "me" });
  const { user, requireAuth, guard, logout } = useAuth();
  const q = useQuery<ConsentRow[]>(() => api.get("/customer/consents"), [], { auth: true });
  const [rows, setRows] = useState<ConsentRow[] | null>(null);
  const cur = rows ?? q.data ?? [];
  const { busy, error, run } = useAction();
  const toast = useToast();
  const [confirmText, setConfirmText] = useState("");
  const [supp, setSupp] = useState({ kind: "support", subject: "", body: "" });

  async function toggle(channel: string, purpose: string, granted: boolean) {
    const next = withConsent(cur, channel, purpose, granted);
    setRows(next);
    const ok = await run(async () => { await api.put("/customer/consents", { channel, purpose, granted, source: "app" }); return true; });
    if (!ok) setRows(q.data ?? []); else toast.show(granted ? "Turned on" : "Turned off");
  }
  async function exportData() {
    const d = await run(() => api.get("/customer/export"));
    if (!d) return;
    const url = URL.createObjectURL(new Blob([JSON.stringify(d, null, 2)], { type: "application/json" }));
    const a = document.createElement("a"); a.href = url; a.download = "my-data.json"; a.click(); URL.revokeObjectURL(url);
  }
  async function del() {
    const ok = await run(async () => { await api.del("/customer/me"); return true; });
    if (ok) { logout(); navigate({ name: "discover" }); toast.show("Account deleted"); }
  }
  async function sendSupport(e: FormEvent) {
    e.preventDefault();
    const ok = await run(() => guard(async () => { await api.post("/customer/support/cases", supp); return true; }));
    if (ok) { toast.show("Sent — we'll get back to you"); setSupp({ kind: "support", subject: "", body: "" }); }
  }
  if (!user) return <div className="grid"><BackBar title="Privacy & data" onBack={back} /><LoginPrompt what="your privacy settings" onLogin={() => void requireAuth().catch(() => {})} /></div>;
  return (
    <div className="grid">
      <BackBar title="Privacy & data" onBack={back} />
      <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
      <Section title="Messages from restaurants">
        <Notice kind="info">Offers and promotions are <b>off</b> unless you turn them on. Order and booking updates are on so you don't miss your table.</Notice>
        {PURPOSES.map((p) => (
          <div key={p} className="card grid">
            <strong>{PURPOSE_INFO[p].title}</strong><span className="muted small">{PURPOSE_INFO[p].help}</span>
            {CHANNELS.map((c) => {
              const on = effectiveConsent(cur, c, p);
              return <label key={c} className="row gap check"><input type="checkbox" checked={on} disabled={busy} onChange={(e) => void toggle(c, p, e.target.checked)} /> {CHANNEL_INFO[c]}</label>;
            })}
          </div>))}
      </Section>
      <Section title="Your data">
        <button disabled={busy} onClick={exportData}>Download my data (JSON)</button>
        <div className="card grid">
          <strong>Delete my account</strong>
          <span className="muted small">Your personal details are erased and you are signed out everywhere. Past orders stay in the restaurant's financial records without your name. This cannot be undone.</span>
          <Field label='Type DELETE to confirm'><input value={confirmText} onChange={(e) => setConfirmText(e.target.value)} autoComplete="off" /></Field>
          <button className="danger" disabled={busy || confirmText !== "DELETE"} onClick={del}>Delete account</button>
        </div>
      </Section>
      <Section title="Help & disputes">
        <form className="grid" onSubmit={sendSupport}>
          <Field label="Topic"><select value={supp.kind} onChange={(e) => setSupp({ ...supp, kind: e.target.value })}><option value="support">Question / help</option><option value="dispute">Payment dispute</option><option value="abuse">Report abuse</option></select></Field>
          <Field label="Subject"><input required value={supp.subject} onChange={(e) => setSupp({ ...supp, subject: e.target.value })} maxLength={200} /></Field>
          <Field label="Details"><textarea rows={3} value={supp.body} onChange={(e) => setSupp({ ...supp, body: e.target.value })} maxLength={4000} /></Field>
          <button disabled={busy || !supp.subject.trim()}>Send</button>
        </form>
      </Section>
      {error && <Notice kind="error">{error}</Notice>}
    </div>
  );
}

export function JobsScreen() {
  const back = useBack({ name: "me" });
  const [q, setQ] = useState("");
  const jobs = useQuery<Job[]>(() => retryAnon(() => getQ("/public/jobs", { q })), [q]);
  const [pick, setPick] = useState<Job | null>(null);
  return (
    <div className="grid">
      <BackBar title="Jobs" onBack={back} />
      <input type="search" placeholder="Search jobs" aria-label="Search jobs" value={q} onChange={(e) => setQ(e.target.value)} />
      <QueryState loading={jobs.loading} error={jobs.error} onRetry={jobs.reload} />
      {!jobs.loading && !jobs.error && ((jobs.data ?? []).length === 0 ? <Empty title="No open jobs" /> : (jobs.data ?? []).map((j) => (
        <div key={j.id} className="card grid">
          <div className="row"><strong>{j.title}</strong><span className="spacer" /><Badge>{j.employment_type.replace("_", " ")}</Badge></div>
          <span className="muted">{j.restaurant}{j.pay_min_cents != null ? ` · ${formatMoney(j.pay_min_cents)}${j.pay_max_cents != null ? `–${formatMoney(j.pay_max_cents)}` : "+"} /month` : ""}{j.closes_at ? ` · apply by ${formatDate(j.closes_at)}` : ""}</span>
          <span className="small">{j.description}</span>
          {pick?.id === j.id ? <ApplyForm job={j} onDone={() => setPick(null)} /> : <button className="primary" onClick={() => setPick(j)}>Apply</button>}
        </div>)))}
    </div>
  );
}

function ApplyForm({ job, onDone }: { job: Job; onDone: () => void }) {
  const { user } = useAuth();
  const [f, setF] = useState({ name: user?.name ?? "", email: user?.email ?? "", phone: user?.phone ?? "", message: "" });
  const { busy, error, run } = useAction();
  const [token, setToken] = useState<string | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const r = await run(() => retryAnon(() => api.post<{ withdraw_token: string }>(`/public/jobs/${job.id}/apply`, f)));
    if (r) setToken(r.withdraw_token);
  }
  if (token) return <Notice kind="ok">Application sent. To withdraw it (and erase your message) use token <code>{token}</code>.<button className="link" onClick={onDone}>Close</button></Notice>;
  return (
    <form className="grid" onSubmit={submit}>
      <Field label="Name"><input required value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
      <Field label="Email"><input required type="email" value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} /></Field>
      <Field label="Phone"><input inputMode="tel" value={f.phone} onChange={(e) => setF({ ...f, phone: e.target.value })} /></Field>
      <Field label="Message"><textarea rows={3} value={f.message} onChange={(e) => setF({ ...f, message: e.target.value })} maxLength={4000} /></Field>
      <Notice kind="info">Your details are shared only with {job.restaurant} for this job.</Notice>
      {error && <Notice kind="error">{error}</Notice>}
      <div className="row gap"><button className="primary" disabled={busy}>Send application</button><button type="button" onClick={onDone}>Cancel</button></div>
    </form>
  );
}
