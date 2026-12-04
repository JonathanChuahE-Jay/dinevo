import { useState, type FormEvent } from "react";
import { formatMoney } from "@ros/api-client";
import { api, retryAnon } from "../lib/api";
import { useAuth } from "../lib/auth";
import { useAction, useQuery } from "../lib/hooks";
import { depositRefundable, formatDateTime } from "../lib/format";
import { useBack } from "../lib/useRoute";
import type { CateringPackage, CateringRequest } from "../lib/types";
import { Badge } from "../components/Badge";
import { PaymentFields, defaultPayment, type PaymentValue } from "../components/PaymentFields";
import { useToast } from "../components/Toast";
import { BackBar, Empty, Field, LoginPrompt, Notice, QueryState, Section } from "../components/ui";

export function CateringForm({ branchId, restaurantName }: { branchId: string; restaurantName: string }) {
  const { guard } = useAuth();
  const pk = useQuery<CateringPackage[]>(() => retryAnon(() => api.get(`/public/restaurants/${branchId}/catering`)), [branchId]);
  const [kind, setKind] = useState<"catering" | "private_dining" | "event">("catering");
  const [pkg, setPkg] = useState("");
  const [when, setWhen] = useState("");
  const [pax, setPax] = useState("20");
  const [name, setName] = useState("");
  const [phone, setPhone] = useState("");
  const [notes, setNotes] = useState("");
  const { busy, error, run } = useAction();
  const [sent, setSent] = useState<CateringRequest | null>(null);
  const chosen = (pk.data ?? []).find((p) => p.id === pkg);
  async function submit(e: FormEvent) {
    e.preventDefault();
    const r = await run(() => guard(() => api.post<CateringRequest>("/customer/catering/requests", {
      branch_id: branchId, package_id: pkg || undefined, kind, event_at: new Date(when).toISOString(), pax: parseInt(pax, 10), contact_name: name.trim(), contact_phone: phone.trim(), notes })));
    if (r) setSent(r);
  }
  if (sent) return <Notice kind="ok">Request sent to {restaurantName}. {sent.quote_cents ? `Quote: ${formatMoney(sent.quote_cents)} — accept it in “My events”.` : "They will reply with a quote."}</Notice>;
  return (
    <form className="grid" onSubmit={submit}>
      <Field label="What are you planning?"><select value={kind} onChange={(e) => setKind(e.target.value as any)}><option value="catering">Catering</option><option value="private_dining">Private dining</option><option value="event">Event</option></select></Field>
      {(pk.data ?? []).length > 0 && <Field label="Package (optional)"><select value={pkg} onChange={(e) => setPkg(e.target.value)}><option value="">Custom — ask for a quote</option>{(pk.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name} · {formatMoney(p.price_per_head_cents)}/head</option>)}</select></Field>}
      {chosen && <Notice kind="info">{chosen.description} · {chosen.min_pax}–{chosen.max_pax} guests · book at least {chosen.lead_days} days ahead. Estimated: {formatMoney(chosen.price_per_head_cents * (parseInt(pax, 10) || 0))}</Notice>}
      <div className="two"><Field label="Date & time"><input type="datetime-local" required value={when} onChange={(e) => setWhen(e.target.value)} /></Field>
        <Field label="Guests"><input type="number" min={1} required value={pax} onChange={(e) => setPax(e.target.value)} /></Field></div>
      <Field label="Contact name"><input required value={name} onChange={(e) => setName(e.target.value)} /></Field>
      <Field label="Contact phone"><input required inputMode="tel" value={phone} onChange={(e) => setPhone(e.target.value)} /></Field>
      <Field label="Notes"><textarea rows={3} value={notes} onChange={(e) => setNotes(e.target.value)} maxLength={2000} placeholder="Dietary needs, venue, budget…" /></Field>
      <Notice kind="warn">Tell the restaurant about every allergy in the notes. Allergen information for a custom menu must be confirmed with the restaurant directly.</Notice>
      {error && <Notice kind="error">{error}</Notice>}
      <button className="primary" disabled={busy}>{busy ? "Sending…" : "Send request"}</button>
    </form>
  );
}

/** My catering / event requests: accept a quote (pays the deposit) or cancel. */
export function MyEventsScreen() {
  const back = useBack({ name: "me" });
  const { user, requireAuth } = useAuth();
  const q = useQuery<CateringRequest[]>(() => api.get("/customer/catering/requests"), [], { auth: true });
  const [pay, setPay] = useState<PaymentValue>(defaultPayment);
  const { busy, error, run } = useAction();
  const toast = useToast();
  return (
    <div className="grid">
      <BackBar title="My events" onBack={back} />
      {!user ? <LoginPrompt what="your events" onLogin={() => void requireAuth().catch(() => {})} /> : <>
        <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
        {error && <Notice kind="error">{error}</Notice>}
        {!q.loading && !q.error && ((q.data ?? []).length === 0 ? <Empty title="No event requests" /> : (q.data ?? []).map((r) => (
          <div key={r.id} className="card grid">
            <div className="row"><strong>{r.restaurant}</strong><span className="spacer" /><Badge tone={r.status === "accepted" ? "green" : "neutral"}>{r.status}</Badge></div>
            <span>{r.kind.replace("_", " ")} · {r.pax} guests · {formatDateTime(r.event_at)}</span>
            {r.quote_cents != null && <span>Quote <b>{formatMoney(r.quote_cents)}</b>{r.deposit_cents > 0 ? ` · deposit ${formatMoney(r.deposit_cents)} (${r.deposit_status})` : ""}</span>}
            {r.status === "quoted" && <>{r.deposit_cents > 0 && <PaymentFields value={pay} onChange={setPay} />}
              <button className="primary" disabled={busy} onClick={() => run(async () => { await api.post(`/customer/catering/requests/${r.id}/accept`, { method: pay.method, reference: pay.reference || undefined }); toast.show("Accepted"); await q.reload(); })}>{r.deposit_cents > 0 ? `Accept & pay ${formatMoney(r.deposit_cents)} deposit` : "Accept quote"}</button></>}
            {(r.status === "requested" || r.status === "quoted" || r.status === "accepted") && <button disabled={busy} onClick={() => {
              const m = r.deposit_status === "held" ? (depositRefundable(r.event_at, Date.now() + 0) && new Date(r.event_at).getTime() - Date.now() >= 7 * 86400000 ? "Cancel? Your deposit will be refunded." : "Cancel? Within 7 days of the event your deposit is NOT refunded.") : "Cancel this request?";
              if (confirm(m)) void run(async () => { await api.post(`/customer/catering/requests/${r.id}/cancel`); toast.show("Cancelled"); await q.reload(); });
            }}>Cancel</button>}
          </div>)))}
      </>}
    </div>
  );
}

void Section;
