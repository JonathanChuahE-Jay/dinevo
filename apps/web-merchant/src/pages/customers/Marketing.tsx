import { useState } from "react";
import { formatMoney } from "@ros/api-client";
import { Icon, Banner, useSession } from "@ros/ui";
import { Card, Load, Page, Status, Tag, useApi, useSubmit } from "../../components/kit";
import { AI_ERRORS, BRANDING_ERRORS, REVIEW_ERRORS } from "../../lib/errors";
import { fmtDateTime } from "../../lib/format";
import { CAMPAIGN_KINDS, CHANNELS, DIETARY, DIETARY_LABEL, HALAL, HALAL_LABEL, adjustPayload, brandingPayload, campaignPayload, campaignResultText, hidePayload, loyaltyPayload, loyaltyRatePerRm, locationPayload, profilePayload, replyPayload, voucherPayload, voucherValueLabel, type CampaignForm, type LoyaltyForm, type VoucherForm } from "../../lib/payloads";
import { fail, ok } from "../../lib/result";

/* ---------- Marketplace profile, location, branding, dietary tags ---------- */
export function ProfilePage() {
  const { api, branchId } = useSession();
  const prof = useApi(() => api.get<any>("/profile"), []);
  const brand = useApi(() => api.get<any>("/branding"), []);
  const items = useApi(() => api.items(), []);
  return (
    <Page title="Marketplace profile" intro="How diners find you in the customer app. Listing needs the Marketplace add-on.">
      <Load q={prof}>{(p) => <ProfileForm initial={p} />}</Load>
      {branchId && <Location branchId={branchId} />}
      <Load q={brand}>{(b) => <BrandingForm initial={b} />}</Load>
      <Card title="Dietary tags (you declare these; diners can filter on them)">
        <Load q={items}>{(list) => <table><thead><tr><th>Dish</th><th>Tags</th></tr></thead><tbody>{list.map((i) => <DietRow key={i.id} item={i} onSaved={items.reload} />)}</tbody></table>}</Load>
      </Card>
    </Page>
  );
}

function ProfileForm({ initial }: { initial: any }) {
  const { api } = useSession();
  const [f, setF] = useState({ listed: !!initial.listed, description: initial.description ?? "", cuisines: (initial.cuisines ?? []).join(", "), price_level: String(initial.price_level ?? 2), phone: initial.phone ?? "", website: initial.website ?? "", logo_url: initial.logo_url ?? "", cover_url: initial.cover_url ?? "", halal_status: initial.halal_status ?? "unknown", accepts_online_orders: !!initial.accepts_online_orders });
  const s = useSubmit();
  return (
    <Card title="Listing">
      <form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(profilePayload(f as any), (p) => api.put("/profile", p)); }}>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.listed} onChange={(e) => setF({ ...f, listed: e.target.checked })} style={{ minHeight: 0 }} /> Show my restaurant in the customer app</label>
        <label>Description<textarea rows={3} maxLength={2000} value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} /></label>
        <div className="form">
          <label>Cuisines (comma separated)<input value={f.cuisines} onChange={(e) => setF({ ...f, cuisines: e.target.value })} placeholder="malay, cafe" /></label>
          <label>Price level<select value={f.price_level} onChange={(e) => setF({ ...f, price_level: e.target.value })}>{[1, 2, 3, 4].map((n) => <option key={n} value={n}>{"$".repeat(n)}</option>)}</select></label>
          <label>Halal status<select value={f.halal_status} onChange={(e) => setF({ ...f, halal_status: e.target.value })}>{HALAL.map((h) => <option key={h} value={h}>{HALAL_LABEL[h]}</option>)}</select></label>
          <label>Phone<input value={f.phone} onChange={(e) => setF({ ...f, phone: e.target.value })} /></label>
        </div>
        <div className="form"><label>Website<input value={f.website} onChange={(e) => setF({ ...f, website: e.target.value })} /></label><label>Logo URL<input value={f.logo_url} onChange={(e) => setF({ ...f, logo_url: e.target.value })} /></label><label>Cover URL<input value={f.cover_url} onChange={(e) => setF({ ...f, cover_url: e.target.value })} /></label></div>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.accepts_online_orders} onChange={(e) => setF({ ...f, accepts_online_orders: e.target.checked })} style={{ minHeight: 0 }} /> Accept online orders</label>
        <Banner kind="info">Only claim “Halal certified” if you hold the certificate — diners rely on it.</Banner>
        <Status error={s.error} done={s.done} /><div><button className="primary" disabled={s.busy}>Save listing</button></div>
      </form>
    </Card>
  );
}

function Location({ branchId }: { branchId: string }) {
  const { api } = useSession();
  const [lat, setLat] = useState(""); const [lng, setLng] = useState("");
  const s = useSubmit();
  return (
    <Card title="Branch location (for “near me” search)">
      <form className="form" onSubmit={(e) => { e.preventDefault(); void s.submit(locationPayload(lat, lng), (p) => api.put(`/branches/${branchId}/location`, p), "Location saved."); }}>
        <label>Latitude<input value={lat} onChange={(e) => setLat(e.target.value)} placeholder="3.1390" /></label>
        <label>Longitude<input value={lng} onChange={(e) => setLng(e.target.value)} placeholder="101.6869" /></label>
        <button type="button" onClick={() => navigator.geolocation?.getCurrentPosition((p) => { setLat(p.coords.latitude.toFixed(5)); setLng(p.coords.longitude.toFixed(5)); })}>Use this device's location</button>
        <button className="primary" disabled={s.busy}>Save</button>
      </form><Status error={s.error} done={s.done} />
    </Card>
  );
}

function BrandingForm({ initial }: { initial: any }) {
  const { api } = useSession();
  const [f, setF] = useState({ app_name: initial.app_name ?? "", primary_colour: initial.primary_colour ?? "#2563eb", logo_url: initial.logo_url ?? "", support_email: initial.support_email ?? "", hide_platform_brand: !!initial.hide_platform_brand });
  const s = useSubmit(BRANDING_ERRORS);
  return (
    <Card title={`Branding (${initial.deployment_mode ?? "shared"} plan)`}>
      <form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(brandingPayload(f), (p) => api.put("/branding", p)); }}>
        <div className="form"><label>App name<input value={f.app_name} onChange={(e) => setF({ ...f, app_name: e.target.value })} maxLength={60} /></label><label>Colour<input type="color" value={f.primary_colour} onChange={(e) => setF({ ...f, primary_colour: e.target.value })} /></label>
          <label>Logo (https)<input value={f.logo_url} onChange={(e) => setF({ ...f, logo_url: e.target.value })} /></label><label>Support email<input value={f.support_email} onChange={(e) => setF({ ...f, support_email: e.target.value })} /></label></div>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.hide_platform_brand} onChange={(e) => setF({ ...f, hide_platform_brand: e.target.checked })} style={{ minHeight: 0 }} /> Hide the platform brand (white-label only)</label>
        <Status error={s.error} done={s.done} /><div><button className="primary" disabled={s.busy}>Save branding</button></div>
      </form>
    </Card>
  );
}

function DietRow({ item, onSaved }: { item: any; onSaved: () => void }) {
  const { api } = useSession();
  const [tags, setTags] = useState<string[]>(item.dietary ?? []);
  const s = useSubmit();
  return (
    <tr><td><b>{item.name}</b></td><td><div className="chips">{DIETARY.map((t) => <label key={t}><input type="checkbox" checked={tags.includes(t)} onChange={(e) => setTags(e.target.checked ? [...tags, t] : tags.filter((x) => x !== t))} />{DIETARY_LABEL[t]}</label>)}</div></td>
      <td><button className="small" disabled={s.busy} onClick={() => void s.submit(ok({ tags }), (p) => api.put(`/menu/items/${item.id}/dietary`, p), "", onSaved)}>Save</button>{s.error && <span className="err"> {s.error}</span>}</td></tr>
  );
}

/* ---------- Loyalty & vouchers ---------- */
export function LoyaltyPage() {
  const { api } = useSession();
  const prog = useApi(() => api.get<any>("/loyalty/program"), []);
  const members = useApi(() => api.get<any[]>("/loyalty/members"), []);
  const vouchers = useApi(() => api.get<any[]>("/vouchers"), []);
  return (
    <Page title="Loyalty & vouchers" intro="Points, stamps and vouchers for your regulars.">
      <Load q={prog}>{(p) => <ProgramForm initial={p} />}</Load>
      <Card title="Vouchers"><VoucherForm onSaved={vouchers.reload} />
        <Load q={vouchers} empty={<p className="muted">No vouchers yet.</p>}>{(rows) => <table><thead><tr><th>Code</th><th>Offer</th><th className="num">Used</th><th>Expires</th><th /></tr></thead><tbody>{rows.map((v) => (
          <tr key={v.id}><td><b>{v.code}</b>{v.customer_id && <Tag>personal</Tag>}<div className="muted small">{v.description}</div></td><td>{voucherValueLabel(v.kind, v.value)}{v.min_spend_cents ? ` · min ${formatMoney(v.min_spend_cents)}` : ""}</td>
            <td className="num">{v.used_count}{v.max_uses ? ` / ${v.max_uses}` : ""}</td><td>{v.expires_at ? fmtDateTime(v.expires_at) : "—"}</td>
            <td><button className="small" onClick={async () => { await api.patch(`/vouchers/${v.id}`, { active: !v.active }); void vouchers.reload(); }}>{v.active ? "Deactivate" : "Activate"}</button></td></tr>))}</tbody></table>}</Load></Card>
      <Card title="Members"><Load q={members} empty={<p className="muted">No members yet. Members appear when a customer is attached to a paid order.</p>}>{(rows) => <table><thead><tr><th>Member</th><th className="num">Points</th><th className="num">Stamps</th><th className="num">Lifetime spend</th><th>Last order</th><th /></tr></thead><tbody>{rows.map((m) => <Member key={m.id} m={m} onSaved={members.reload} />)}</tbody></table>}</Load></Card>
    </Page>
  );
}

function ProgramForm({ initial }: { initial: any }) {
  const { api } = useSession();
  const [f, setF] = useState<LoyaltyForm>({ enabled: !!initial.enabled, points_per_rm: String(initial.points_per_rm ?? 1), point_value_cents: String(initial.point_value_cents ?? 1), stamp_min_spend: ((initial.stamp_min_spend_cents ?? 0) / 100).toFixed(2), stamp_target: String(initial.stamp_target ?? 0), stamp_reward: ((initial.stamp_reward_voucher_cents ?? 0) / 100).toFixed(2), referral_bonus_points: String(initial.referral_bonus_points ?? 0), platform_rewards: !!initial.platform_rewards });
  const s = useSubmit();
  const rate = loyaltyRatePerRm(parseFloat(f.points_per_rm) || 0, parseFloat(f.point_value_cents) || 0);
  return (
    <Card title="Programme rules">
      <form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(loyaltyPayload(f), (p) => api.put("/loyalty/program", p)); }}>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.enabled} onChange={(e) => setF({ ...f, enabled: e.target.checked })} style={{ minHeight: 0 }} /> Programme enabled</label>
        <div className="form"><label>Points per RM spent<input inputMode="decimal" value={f.points_per_rm} onChange={(e) => setF({ ...f, points_per_rm: e.target.value })} /></label><label>Value of 1 point (sen)<input inputMode="decimal" value={f.point_value_cents} onChange={(e) => setF({ ...f, point_value_cents: e.target.value })} /></label></div>
        <Banner kind={rate > 100 ? "error" : "info"}>Customers get back {rate.toFixed(0)} sen for every RM1 spent ({rate.toFixed(0)}%). This can never exceed 100 sen.</Banner>
        <div className="form"><label>Stamps for a reward (0 = off)<input value={f.stamp_target} onChange={(e) => setF({ ...f, stamp_target: e.target.value })} /></label><label>Min spend per stamp (RM)<input value={f.stamp_min_spend} onChange={(e) => setF({ ...f, stamp_min_spend: e.target.value })} /></label><label>Reward voucher (RM)<input value={f.stamp_reward} onChange={(e) => setF({ ...f, stamp_reward: e.target.value })} /></label><label>Referral bonus (points)<input value={f.referral_bonus_points} onChange={(e) => setF({ ...f, referral_bonus_points: e.target.value })} /></label></div>
        <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.platform_rewards} onChange={(e) => setF({ ...f, platform_rewards: e.target.checked })} style={{ minHeight: 0 }} /> Join platform-wide rewards (customers can spend points across participating restaurants; you fund points you issue)</label>
        <Status error={s.error} done={s.done} /><div><button className="primary" disabled={s.busy}>Save rules</button></div>
      </form>
    </Card>
  );
}

function VoucherForm({ onSaved }: { onSaved: () => void }) {
  const { api } = useSession();
  const blank: VoucherForm = { code: "", description: "", kind: "percent", value: "10", min_spend: "", max_uses: "", per_customer_limit: "1", starts_at: "", expires_at: "" };
  const [f, setF] = useState(blank);
  const s = useSubmit();
  return (
    <form className="form" onSubmit={(e) => { e.preventDefault(); void s.submit(voucherPayload(f), (p) => api.post("/vouchers", p), "Voucher created.", () => { setF(blank); onSaved(); }); }}>
      <label>Code<input value={f.code} onChange={(e) => setF({ ...f, code: e.target.value })} required /></label>
      <label>Type<select value={f.kind} onChange={(e) => setF({ ...f, kind: e.target.value as any })}><option value="percent">% off</option><option value="fixed">RM off</option></select></label>
      <label>{f.kind === "percent" ? "Percent" : "Amount (RM)"}<input value={f.value} onChange={(e) => setF({ ...f, value: e.target.value })} /></label>
      <label>Min spend (RM)<input value={f.min_spend} onChange={(e) => setF({ ...f, min_spend: e.target.value })} /></label>
      <label>Max uses<input value={f.max_uses} onChange={(e) => setF({ ...f, max_uses: e.target.value })} placeholder="unlimited" /></label>
      <label>Expires<input type="datetime-local" value={f.expires_at} onChange={(e) => setF({ ...f, expires_at: e.target.value })} /></label>
      <button className="primary" disabled={s.busy}>Create</button><Status error={s.error} done={s.done} />
    </form>
  );
}

function Member({ m, onSaved }: { m: any; onSaved: () => void }) {
  const { api } = useSession();
  const [open, setOpen] = useState(false); const [pts, setPts] = useState(""); const [why, setWhy] = useState("");
  const s = useSubmit();
  return (
    <tr><td className="small">{String(m.customer_id).slice(0, 8)} <Tag>{m.tier}</Tag></td><td className="num">{m.points}</td><td className="num">{m.stamps}</td><td className="num">{formatMoney(m.lifetime_spend_cents)}</td><td>{m.last_order_at ? fmtDateTime(m.last_order_at) : "—"}</td>
      <td>{open ? <span className="row gap wrap"><input style={{ width: 80 }} placeholder="±points" value={pts} onChange={(e) => setPts(e.target.value)} /><input placeholder="Reason" value={why} onChange={(e) => setWhy(e.target.value)} /><button className="small" disabled={s.busy} onClick={() => void s.submit(adjustPayload(pts, why), (p) => api.post(`/loyalty/members/${m.id}/adjust`, p), "", () => { setOpen(false); onSaved(); })}>Apply</button>{s.error && <span className="err">{s.error}</span>}</span> : <button className="small" onClick={() => setOpen(true)}>Adjust</button>}</td></tr>
  );
}

/* ---------- Campaigns ---------- */
export function CampaignsPage() {
  const { api } = useSession();
  const list = useApi(() => api.get<any[]>("/campaigns"), []);
  const blank: CampaignForm = { name: "", kind: "manual", channel: "email", subject: "", body: "", reengage_days: "30", voucher: "" };
  const [f, setF] = useState(blank);
  const s = useSubmit(AI_ERRORS);
  const run = useSubmit();
  const [result, setResult] = useState<Record<string, string>>({});
  return (
    <Page title="Campaigns" intro="Messages go only to customers who have opted in to marketing from you on that channel.">
      <Card title="New campaign">
        <form className="grid" onSubmit={(e) => { e.preventDefault(); void s.submit(campaignPayload(f), (p) => api.post("/campaigns", p), "Campaign created.", () => { setF(blank); void list.reload(); }); }}>
          <div className="form"><label>Name<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></label>
            <label>Type<select value={f.kind} onChange={(e) => setF({ ...f, kind: e.target.value as any })}>{CAMPAIGN_KINDS.map((k) => <option key={k}>{k}</option>)}</select></label>
            <label>Channel<select value={f.channel} onChange={(e) => setF({ ...f, channel: e.target.value as any })}>{CHANNELS.map((c) => <option key={c}>{c}</option>)}</select></label>
            {f.kind === "reengage" && <label>Inactive for (days)<input value={f.reengage_days} onChange={(e) => setF({ ...f, reengage_days: e.target.value })} /></label>}
            <label>Voucher with message (RM)<input value={f.voucher} onChange={(e) => setF({ ...f, voucher: e.target.value })} /></label></div>
          <label>Subject<input value={f.subject} onChange={(e) => setF({ ...f, subject: e.target.value })} /></label>
          <label>Message<textarea rows={3} maxLength={1000} value={f.body} onChange={(e) => setF({ ...f, body: e.target.value })} /></label>
          <div className="row gap"><button type="button" disabled={s.busy} onClick={() => void s.submit(f.name.trim() ? ok({ goal: f.name, offer: f.voucher ? `RM${f.voucher} voucher` : "", channel: f.channel }) : fail("Give the campaign a name first — it is used as the goal."), (p) => api.post<{ suggestion: string }>("/ai/marketing-copy", p), "Suggestion added — edit before saving.", (r) => setF((x) => ({ ...x, body: r.suggestion })))}>Suggest copy with AI</button><button className="primary" disabled={s.busy}>Create</button></div>
          <Status error={s.error} done={s.done} />
        </form>
      </Card>
      <Card title="Campaigns"><Status error={run.error} /><Load q={list} empty={<p className="muted">No campaigns yet.</p>}>{(rows) => <table><thead><tr><th>Name</th><th>Type</th><th>Channel</th><th>Last run</th><th /></tr></thead><tbody>{rows.map((c) => (
        <tr key={c.id}><td><b>{c.name}</b><div className="muted small">{c.body}</div>{result[c.id] && <div className="small">{result[c.id]}</div>}</td><td>{c.kind}</td><td>{c.channel}</td><td>{c.last_run_at ? fmtDateTime(c.last_run_at) : "never"}</td>
          <td><button className="small" disabled={run.busy} onClick={() => confirm(`Send “${c.name}” now to opted-in members?`) && void run.submit(ok(c.id), (id) => api.post<{ queued: number; skipped_no_consent: number }>(`/campaigns/${id}/run`), "", (r) => { setResult((x) => ({ ...x, [c.id]: campaignResultText(r) })); void list.reload(); })}>Run now</button></td></tr>))}</tbody></table>}</Load></Card>
    </Page>
  );
}

/* ---------- Inbox & reviews ---------- */
export function InboxPage() {
  const { api, can } = useSession();
  const convs = useApi(() => api.get<any[]>("/conversations"), []);
  const [open, setOpen] = useState<string | null>(null);
  return (
    <Page title="Inbox" intro="Messages from customers. Replies are sent to their app.">
      <Load q={convs} empty={<p className="muted">No conversations yet.</p>}>{(rows) => <div className="grid">{rows.map((c) => (
        <div key={c.id} className="card grid"><button className="link" style={{ textAlign: "left" }} onClick={() => setOpen(open === c.id ? null : c.id)}><b>{c.customer || "Guest"}</b> — {c.subject || "Conversation"} {c.unread > 0 && <Tag kind="warn">{c.unread} new</Tag>} <span className="muted small">{fmtDateTime(c.last_message_at)}</span></button>
          {open === c.id && <Thread id={c.id} onSent={convs.reload} />}</div>))}</div>}</Load>
      {can("reviews.manage") && <Reviews />}
    </Page>
  );
}

function Thread({ id, onSent }: { id: string; onSent: () => void }) {
  const { api } = useSession();
  const q = useApi(() => api.get<any[]>(`/conversations/${id}`), [id]);
  const [t, setT] = useState("");
  const s = useSubmit();
  return (
    <div className="grid"><Load q={q}>{(ms) => <div className="grid">{ms.map((m) => <div key={m.id} className={m.sender_kind === "customer" ? "" : "right"}><span className="tag">{m.sender_kind}</span> {m.body} <span className="muted small">{fmtDateTime(m.created_at)}</span></div>)}</div>}</Load>
      <form className="row gap" onSubmit={(e) => { e.preventDefault(); void s.submit(replyPayload(t), (p) => api.post(`/conversations/${id}/messages`, { body: p }), "", () => { setT(""); void q.reload(); onSent(); }); }}><input style={{ flex: 1 }} value={t} onChange={(e) => setT(e.target.value)} placeholder="Write a reply" /><button className="primary" disabled={s.busy}>Send</button></form><Status error={s.error} />
    </div>
  );
}

function Reviews() {
  const { api } = useSession();
  const q = useApi(() => api.get<any[]>("/reviews"), []);
  const sent = useApi(() => api.post<any>("/ai/sentiment"), []);
  const s = useSubmit(REVIEW_ERRORS);
  const [reply, setReply] = useState<Record<string, string>>({});
  return (
    <Card title="Reviews">
      <Load q={sent}>{(d) => <p className="muted">Last 90 days: {d.count} reviews · average score {d.average_score?.toFixed?.(2)} · {d.breakdown?.positive ?? 0} positive, {d.breakdown?.neutral ?? 0} neutral, {d.breakdown?.negative ?? 0} negative{(d.top_themes ?? []).length ? ` · themes: ${d.top_themes.map((t: any) => `${t.theme} (${t.mentions})`).join(", ")}` : ""}</p>}</Load>
      <Status error={s.error} done={s.done} />
      <Load q={q} empty={<p className="muted">No reviews yet.</p>}>{(rows) => <div className="grid">{rows.map((r) => (
        <div key={r.id} className="card grid"><div><span className="review-rating" role="img" aria-label={`${r.rating} out of 5 stars`}>{Array.from({ length: 5 }, (_, i) => <span key={i} className={i < r.rating ? "filled" : ""}><Icon name="star" size={16} /></span>)}</span> {r.status === "hidden" && <Tag kind="err">hidden</Tag>}{r.flagged && <Tag kind="warn">flagged</Tag>} <span className="muted small">{fmtDateTime(r.created_at)}</span></div><div>{r.body}</div>
          {r.reply ? <div className="muted">Your reply: {r.reply}</div> : <div className="row gap"><input style={{ flex: 1 }} placeholder="Reply publicly" value={reply[r.id] ?? ""} onChange={(e) => setReply({ ...reply, [r.id]: e.target.value })} /><button className="small" onClick={() => void s.submit(replyPayload(reply[r.id] ?? "", 1000), (p) => api.post(`/reviews/${r.id}/reply`, { reply: p }), "Reply posted.", () => void q.reload())}>Reply</button></div>}
          {r.flagged && r.status !== "hidden" && <button className="small" onClick={() => { const why = prompt("Why should this review be hidden?") ?? ""; void s.submit(hidePayload(why), (p) => api.post(`/reviews/${r.id}/hide`, p), "Hidden.", () => void q.reload()); }}>Hide (abusive)</button>}</div>))}</div>}</Load>
    </Card>
  );
}
