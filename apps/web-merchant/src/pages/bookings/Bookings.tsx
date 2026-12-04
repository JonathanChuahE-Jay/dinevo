import { useEffect, useState } from "react";
import { formatMoney, today } from "@ros/api-client";
import { Banner, Icon, useSession } from "@ros/ui";
import { Card, Load, Page, Status, Tag, useApi, useSubmit } from "../../components/kit";
import { addDays, fmtTime } from "../../lib/format";
import { bookingSettingsPayload, manualBookingPayload, reservationActions, waitActions, walkInPayload, type BookingForm } from "../../lib/payloads";
import { ok } from "../../lib/result";

export function BookingsPage() {
  const { api, branchId } = useSession();
  if (!branchId) return <Banner kind="info">Choose a branch first.</Banner>;
  return (
    <Page title="Bookings & queue" intro="Reservations, walk-in queue and booking rules for this branch.">
      <Queue branchId={branchId} />
      <Day branchId={branchId} />
      <Settings branchId={branchId} />
      <span hidden>{api ? "" : ""}</span>
    </Page>
  );
}

function Queue({ branchId }: { branchId: string }) {
  const { api } = useSession();
  const q = useApi(() => api.get<any[]>(`/branches/${branchId}/waitlist`), [branchId]);
  useEffect(() => { const t = setInterval(() => void q.reload(), 10_000); return () => clearInterval(t); }, [branchId]); // eslint-disable-line react-hooks/exhaustive-deps
  const [f, setF] = useState({ guest_name: "", guest_phone: "", party_size: "2" });
  const s = useSubmit();
  const act = useSubmit();
  return (
    <Card title="Queue (live)" actions={<span className="muted small">refreshes every 10 s</span>}>
      <form className="form" onSubmit={(e) => { e.preventDefault(); void s.submit(walkInPayload(f), (p) => api.post(`/branches/${branchId}/waitlist`, p), "Added to the queue.", () => { setF({ ...f, guest_name: "", guest_phone: "" }); void q.reload(); }); }}>
        <label>Walk-in name<input value={f.guest_name} onChange={(e) => setF({ ...f, guest_name: e.target.value })} /></label>
        <label>Phone<input value={f.guest_phone} onChange={(e) => setF({ ...f, guest_phone: e.target.value })} /></label>
        <label>Guests<input style={{ width: 70 }} value={f.party_size} onChange={(e) => setF({ ...f, party_size: e.target.value })} /></label>
        <button className="primary" disabled={s.busy}>Add</button>
      </form>
      <Status error={s.error || act.error} />
      <Load q={q} empty={<p className="muted">Nobody is waiting.</p>}>{(rows) => <table><thead><tr><th>#</th><th>Party</th><th>Guests</th><th>Wait</th><th>Status</th><th /></tr></thead><tbody>{rows.map((w) => (
        <tr key={w.id}><td><b>{w.ticket_no}</b></td><td>{w.guest_name}<div className="muted small">{w.guest_phone}</div></td><td>{w.party_size}</td><td>{w.eta_minutes} min</td><td><Tag kind={w.status === "called" ? "ok" : ""}>{w.status}</Tag></td>
          <td className="row gap wrap">{waitActions(w.status).map((a) => <button key={a.status} className="small" disabled={act.busy} onClick={() => void act.submit(ok(a.status), (st) => api.post(`/waitlist/${w.id}/status`, { status: st }), "", () => void q.reload())}>{a.label}</button>)}</td></tr>))}</tbody></table>}</Load>
    </Card>
  );
}

function Day({ branchId }: { branchId: string }) {
  const { api } = useSession();
  const [date, setDate] = useState(today());
  const q = useApi(() => api.get<any[]>(`/branches/${branchId}/reservations?date=${date}`), [branchId, date]);
  const [f, setF] = useState({ guest_name: "", guest_phone: "", party_size: "2", starts_at: "", notes: "" });
  const s = useSubmit();
  const act = useSubmit();
  return (
    <Card title="Reservations" actions={<><button className="small" aria-label="Previous day" onClick={() => setDate(addDays(date, -1))}><Icon name="arrow-left" size={18} /></button><input type="date" value={date} onChange={(e) => setDate(e.target.value)} /><button className="small" aria-label="Next day" onClick={() => setDate(addDays(date, 1))}><Icon name="arrow-right" size={18} /></button></>}>
      <Load q={q} empty={<p className="muted">No reservations on this day.</p>}>{(rows) => <table><thead><tr><th>Time</th><th>Guest</th><th>Guests</th><th>Deposit</th><th>Status</th><th /></tr></thead><tbody>{rows.map((r) => (
        <tr key={r.id}><td><b>{fmtTime(r.starts_at)}</b></td><td>{r.guest_name}<div className="muted small">{r.guest_phone}{r.notes ? ` · ${r.notes}` : ""}</div></td><td>{r.party_size}</td>
          <td>{r.deposit_cents ? `${formatMoney(r.deposit_cents)} (${r.deposit_status})` : "—"}</td><td><Tag kind={r.status === "confirmed" ? "ok" : r.status === "cancelled" || r.status === "no_show" ? "err" : ""}>{r.status.replace("_", " ")}</Tag></td>
          <td className="row gap wrap">{reservationActions(r.status).map((a) => <button key={a.status} className="small" disabled={act.busy} onClick={() => { if (a.status === "no_show" && r.deposit_status === "held" && !confirm("A no-show forfeits the held deposit. Continue?")) return; void act.submit(ok(a.status), (st) => api.post(`/reservations/${r.id}/status`, { status: st, reason: st === "cancelled" ? "cancelled by restaurant" : undefined }), "", () => void q.reload()); }}>{a.label}</button>)}</td></tr>))}</tbody></table>}</Load>
      <Status error={act.error} />
      <h4 style={{ margin: 0 }}>Add a booking by phone</h4>
      <form className="form" onSubmit={(e) => { e.preventDefault(); void s.submit(manualBookingPayload(f), (p) => api.post(`/branches/${branchId}/reservations`, p), "Booked (deposit waived for staff bookings).", () => { setF({ ...f, guest_name: "", guest_phone: "", notes: "" }); void q.reload(); }); }}>
        <label>Name<input value={f.guest_name} onChange={(e) => setF({ ...f, guest_name: e.target.value })} /></label><label>Phone<input value={f.guest_phone} onChange={(e) => setF({ ...f, guest_phone: e.target.value })} /></label>
        <label>Guests<input style={{ width: 70 }} value={f.party_size} onChange={(e) => setF({ ...f, party_size: e.target.value })} /></label><label>When<input type="datetime-local" value={f.starts_at} onChange={(e) => setF({ ...f, starts_at: e.target.value })} /></label>
        <label>Notes<input value={f.notes} onChange={(e) => setF({ ...f, notes: e.target.value })} /></label><button className="primary" disabled={s.busy}>Book</button>
      </form><Status error={s.error} done={s.done} />
    </Card>
  );
}

function Settings({ branchId }: { branchId: string }) {
  const { api } = useSession();
  const q = useApi(() => api.get<any>(`/branches/${branchId}/booking-settings`), [branchId]);
  return <Card title="Booking rules"><Load q={q}>{(d) => <SettingsForm key={branchId} branchId={branchId} d={d} />}</Load></Card>;
}

function SettingsForm({ branchId, d }: { branchId: string; d: any }) {
  const { api } = useSession();
  const [f, setF] = useState<BookingForm>({ enabled: !!d.enabled, slot_minutes: String(d.slot_minutes), default_duration_min: String(d.default_duration_min), max_covers_per_slot: String(d.max_covers_per_slot), max_party_size: String(d.max_party_size), min_notice_minutes: String(d.min_notice_minutes), horizon_days: String(d.horizon_days), deposit_per_head: (d.deposit_per_head_cents / 100).toFixed(2), open_time: d.open_time, close_time: d.close_time, avg_turn_minutes: String(d.avg_turn_minutes) });
  const s = useSubmit();
  const set = (k: keyof BookingForm, v: any) => setF({ ...f, [k]: v });
  const field = (k: keyof BookingForm, label: string, w?: number) => <label key={k}>{label}<input style={w ? { width: w } : undefined} value={String(f[k])} onChange={(e) => set(k, e.target.value)} /></label>;
  return (
    <form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(bookingSettingsPayload(f), (p) => api.put(`/branches/${branchId}/booking-settings`, p)); }}>
      <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.enabled} onChange={(e) => set("enabled", e.target.checked)} style={{ minHeight: 0 }} /> Accept online bookings & queue tickets</label>
      <div className="form">{field("open_time", "Opens (HH:MM)", 90)}{field("close_time", "Closes (HH:MM)", 90)}{field("slot_minutes", "Slot (min)", 80)}{field("default_duration_min", "Table time (min)", 90)}{field("max_covers_per_slot", "Covers per slot", 90)}{field("max_party_size", "Max party", 80)}</div>
      <div className="form">{field("min_notice_minutes", "Min notice (min)", 100)}{field("horizon_days", "Book ahead (days)", 100)}{field("deposit_per_head", "Deposit per guest (RM)", 130)}{field("avg_turn_minutes", "Queue min per party", 120)}</div>
      <Banner kind="info">Deposits are taken online through the payment gateway, refunded if the guest cancels 24h+ ahead, and kept on a no-show.</Banner>
      <Status error={s.error} done={s.done} /><div><button className="primary" disabled={s.busy}>Save rules</button></div>
    </form>
  );
}
