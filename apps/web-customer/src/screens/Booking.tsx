import { useEffect, useMemo, useState, type FormEvent } from "react";
import { ApiError, formatMoney, newId } from "@ros/api-client";
import { getQ, retryAnon, api } from "../lib/api";
import { useAuth } from "../lib/auth";
import { errorMessage } from "../lib/errors";
import { useAction, useNow, useQuery } from "../lib/hooks";
import { createAttempt } from "../lib/attempt";
import { addDays, depositRefundable, depositTotal, formatDateTime, formatTime, localDateISO } from "../lib/format";
import { navigate, useBack } from "../lib/useRoute";
import type { Availability, Reservation, WaitEntry } from "../lib/types";
import { Badge } from "../components/Badge";
import { PaymentFields, defaultPayment, type PaymentValue } from "../components/PaymentFields";
import { useToast } from "../components/Toast";
import { BackBar, Empty, Field, LoginPrompt, Notice, QueryState, Section } from "../components/ui";

export function BookTable({ branchId, restaurantName, bookingsEnabled }: { branchId: string; restaurantName: string; bookingsEnabled: boolean }) {
  const { user } = useAuth();
  const toast = useToast();
  const [date, setDate] = useState(localDateISO(addDays(new Date(), 1)));
  const [party, setParty] = useState(2);
  const [slot, setSlot] = useState<string | null>(null);
  const [name, setName] = useState(user?.name ?? "");
  const [phone, setPhone] = useState(user?.phone ?? "");
  const [notes, setNotes] = useState("");
  const [pay, setPay] = useState<PaymentValue>(defaultPayment);
  const [attempt] = useState(() => createAttempt(newId));
  const avail = useQuery<Availability>(() => retryAnon(() => getQ(`/public/branches/${branchId}/availability`, { date, party })), [branchId, date, party], { enabled: bookingsEnabled });
  const { busy, error, run } = useAction();
  const [done, setDone] = useState<Reservation | null>(null);

  useEffect(() => { setSlot(null); }, [date, party]);
  const deposit = depositTotal(avail.data?.deposit_per_head_cents ?? 0, party);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!slot) return;
    const r = await run(() => retryAnon(() => api.post<Reservation>(`/public/branches/${branchId}/reservations`, {
      guest_name: name.trim(), guest_phone: phone.trim(), party_size: party, starts_at: slot, notes,
      ...(deposit > 0 ? { deposit_method: pay.method, deposit_reference: pay.reference || undefined } : {}),
    })));
    if (r) { attempt.reset(); setDone(r); toast.show("Table booked"); }
  }

  if (!bookingsEnabled) return <Notice kind="info">{restaurantName} is not taking online bookings. Try joining the queue or message the restaurant.</Notice>;
  if (done) return <BookingDone r={done} />;
  const slots = avail.data?.slots ?? [];
  return (
    <form className="grid" onSubmit={submit}>
      <div className="two">
        <Field label="Date"><input type="date" required min={localDateISO()} value={date} onChange={(e) => setDate(e.target.value)} /></Field>
        <Field label="Guests">
          <select value={party} onChange={(e) => setParty(+e.target.value)}>{Array.from({ length: 12 }, (_, i) => i + 1).map((n) => <option key={n}>{n}</option>)}</select>
        </Field>
      </div>
      <QueryState loading={avail.loading} error={avail.error} onRetry={avail.reload} label="Checking availability…" />
      {!avail.loading && !avail.error && (slots.length === 0
        ? <Empty title="No tables available">Try another date or party size.</Empty>
        : <div className="chips" role="radiogroup" aria-label="Available times">
            {slots.map((s) => (
              <button type="button" key={s.starts_at} role="radio" aria-checked={slot === s.starts_at} className={`chip ${slot === s.starts_at ? "on" : ""}`} onClick={() => setSlot(s.starts_at)}>{formatTime(s.starts_at)}</button>
            ))}
          </div>)}
      {slot && <>
        <Field label="Name"><input required value={name} onChange={(e) => setName(e.target.value)} maxLength={100} autoComplete="name" /></Field>
        <Field label="Mobile number" hint="So the restaurant can reach you"><input required inputMode="tel" value={phone} onChange={(e) => setPhone(e.target.value)} autoComplete="tel" /></Field>
        <Field label="Notes (optional)"><textarea rows={2} value={notes} onChange={(e) => setNotes(e.target.value)} maxLength={500} /></Field>
        {deposit > 0 && <>
          <Notice kind="info">A deposit of <b>{formatMoney(deposit)}</b> is required ({formatMoney(avail.data?.deposit_per_head_cents ?? 0)} per guest). It is <b>refunded if you cancel at least 24 hours before</b> your booking, and counted towards your bill when you dine.</Notice>
          <PaymentFields value={pay} onChange={setPay} />
        </>}
        {error && <Notice kind="error">{error}</Notice>}
        <button className="primary" disabled={busy || !name.trim() || !phone.trim()}>{busy ? "Booking…" : deposit > 0 ? `Pay ${formatMoney(deposit)} & book` : "Book table"}</button>
      </>}
    </form>
  );
}

function BookingDone({ r }: { r: Reservation }) {
  const link = r.manage_token ? `${location.origin}${location.pathname}#/reservation/${r.manage_token}` : "";
  return (
    <div className="grid">
      <Notice kind="ok">Booked! {formatDateTime(r.starts_at)} · {r.party_size} guest{r.party_size > 1 ? "s" : ""}</Notice>
      {r.deposit_cents > 0 && <p className="muted">Deposit held: {formatMoney(r.deposit_cents)}</p>}
      {link && <><p className="small">Save this link to view or cancel your booking{`: `}</p><input readOnly value={link} onFocus={(e) => e.currentTarget.select()} aria-label="Booking link" />
        <button className="primary" onClick={() => navigate({ name: "reservation", token: r.manage_token! })}>View booking</button></>}
    </div>
  );
}

export function JoinQueue({ branchId, restaurantName }: { branchId: string; restaurantName: string }) {
  const { user } = useAuth();
  const [name, setName] = useState(user?.name ?? "");
  const [phone, setPhone] = useState(user?.phone ?? "");
  const [party, setParty] = useState(2);
  const { busy, error, run } = useAction();
  async function submit(e: FormEvent) {
    e.preventDefault();
    const w = await run(() => retryAnon(() => api.post<WaitEntry>(`/public/branches/${branchId}/waitlist`, { guest_name: name.trim(), guest_phone: phone.trim(), party_size: party })));
    if (w?.token) { try { localStorage.setItem("ros.queue", w.token); } catch { /* ignore */ } navigate({ name: "queue", token: w.token }); }
  }
  return (
    <form className="grid" onSubmit={submit}>
      <Notice kind="info">Join {restaurantName}'s queue from your phone. You will see your place and estimated wait, and can leave at any time.</Notice>
      <Field label="Name"><input required value={name} onChange={(e) => setName(e.target.value)} maxLength={100} /></Field>
      <Field label="Mobile number"><input required inputMode="tel" value={phone} onChange={(e) => setPhone(e.target.value)} /></Field>
      <Field label="Guests"><select value={party} onChange={(e) => setParty(+e.target.value)}>{Array.from({ length: 12 }, (_, i) => i + 1).map((n) => <option key={n}>{n}</option>)}</select></Field>
      {error && <Notice kind="error">{error}</Notice>}
      <button className="primary" disabled={busy}>{busy ? "Joining…" : "Join the queue"}</button>
    </form>
  );
}

/** Live queue ticket (#/queue/<token>). */
export function QueueScreen({ token }: { token: string }) {
  const back = useBack({ name: "reservations" });
  const q = useQuery<WaitEntry>(() => api.get(`/public/waitlist/${token}`), [token]);
  const now = useNow(10_000);
  const { busy, error, run } = useAction();
  useEffect(() => { void q.reload(); }, [now]); // eslint-disable-line react-hooks/exhaustive-deps
  const w = q.data;
  const label: Record<string, string> = { waiting: "Waiting", called: "Your table is ready!", seated: "Seated — enjoy your meal", left: "You left the queue", no_show: "Marked as no-show" };
  return (
    <div className="grid">
      <BackBar title="Queue ticket" onBack={back} />
      {!w ? <QueryState loading={q.loading} error={q.error} onRetry={q.reload} /> : <>
        <div className="card center-text">
          <div className="muted small">Ticket</div><div className="bigcode">#{w.ticket_no}</div>
          <Badge tone={w.status === "called" ? "green" : "neutral"}>{label[w.status] ?? w.status}</Badge>
          {w.status === "waiting" && <p><b>{w.position === 1 ? "You're next" : `${w.position - 1} part${w.position - 1 === 1 ? "y" : "ies"} ahead`}</b>{w.eta_minutes > 0 && <> · about {w.eta_minutes} min</>}</p>}
          {w.status === "called" && <Notice kind="ok">Please go to the host stand now.</Notice>}
        </div>
        {(w.status === "waiting" || w.status === "called") && <button disabled={busy} onClick={() => confirm("Leave the queue?") && run(async () => { await api.post(`/public/waitlist/${token}/leave`); await q.reload(); })}>Leave the queue</button>}
        {error && <Notice kind="error">{error}</Notice>}
        <p className="muted small">Updates automatically every 10 seconds.</p>
      </>}
    </div>
  );
}

/** A single booking opened from its private link (#/reservation/<token>). */
export function ReservationScreen({ token }: { token: string }) {
  const back = useBack({ name: "reservations" });
  const q = useQuery<Reservation>(() => api.get(`/public/reservations/${token}`), [token]);
  const { busy, error, run } = useAction();
  const toast = useToast();
  const r = q.data;
  async function cancel() {
    if (!r) return;
    const refund = depositRefundable(r.starts_at);
    const msg = r.deposit_cents > 0 ? (refund ? "Cancel this booking? Your deposit will be refunded." : "Cancel this booking? It is within 24 hours, so your deposit will NOT be refunded.") : "Cancel this booking?";
    if (!confirm(msg)) return;
    const out = await run(() => api.post<Reservation>(`/public/reservations/${token}/cancel`));
    if (out) { toast.show("Booking cancelled"); await q.reload(); }
  }
  return (
    <div className="grid">
      <BackBar title="Your booking" onBack={back} />
      {!r ? <QueryState loading={q.loading} error={q.error} onRetry={q.reload} /> : <div className="card grid">
        <strong>{formatDateTime(r.starts_at)}</strong>
        <span>{r.party_size} guest{r.party_size > 1 ? "s" : ""} · {r.guest_name}</span>
        <Badge tone={r.status === "confirmed" ? "green" : "neutral"}>{r.status.replace("_", " ")}</Badge>
        {r.deposit_cents > 0 && <span className="muted">Deposit {formatMoney(r.deposit_cents)} — {r.deposit_status}</span>}
        {(r.status === "confirmed" || r.status === "pending_deposit") && <button disabled={busy} onClick={cancel}>Cancel booking</button>}
        {error && <Notice kind="error">{error}</Notice>}
      </div>}
    </div>
  );
}

/** My reservations + my current queue ticket (Book tab). */
export function ReservationsScreen() {
  const { user, requireAuth } = useAuth();
  const q = useQuery<(Reservation & { restaurant: string })[]>(() => api.get("/customer/reservations"), [], { auth: true });
  const ticket = useMemo(() => { try { return localStorage.getItem("ros.queue"); } catch { return null; } }, []);
  const upcoming = (q.data ?? []).filter((r) => r.status === "confirmed" || r.status === "pending_deposit");
  const past = (q.data ?? []).filter((r) => !upcoming.includes(r));
  return (
    <div className="grid">
      <h1>Bookings</h1>
      {ticket && <button onClick={() => navigate({ name: "queue", token: ticket })}>Open my queue ticket</button>}
      {!user ? <LoginPrompt what="your reservations" onLogin={() => void requireAuth().catch(() => {})} /> : <>
        <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
        {!q.loading && !q.error && <>
          <Section title="Upcoming">
            {upcoming.length === 0 ? <Empty title="No upcoming bookings">Find a restaurant and book a table.</Empty> : upcoming.map((r) => <ResRow key={r.id} r={r} />)}
          </Section>
          {past.length > 0 && <Section title="Past">{past.map((r) => <ResRow key={r.id} r={r} />)}</Section>}
        </>}
      </>}
      <button className="link" onClick={() => navigate({ name: "discover" })}>Find a restaurant</button>
    </div>
  );
}

function ResRow({ r }: { r: Reservation & { restaurant?: string } }) {
  return (
    <button className="card list-row" onClick={() => r.manage_token && navigate({ name: "reservation", token: r.manage_token })} disabled={!r.manage_token}>
      <strong>{r.restaurant ?? "Restaurant"}</strong>
      <span className="muted">{formatDateTime(r.starts_at)} · {r.party_size} guests</span>
      <Badge tone={r.status === "confirmed" ? "green" : "neutral"}>{r.status.replace("_", " ")}</Badge>
    </button>
  );
}

void ApiError; void errorMessage;
