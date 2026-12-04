import { useEffect, useState, type FormEvent } from "react";
import { formatMoney, newId } from "@ros/api-client";
import { api, retryAnon } from "../lib/api";
import { useAuth } from "../lib/auth";
import { useAction, useNow, useQuery } from "../lib/hooks";
import { createAttempt } from "../lib/attempt";
import { formatCountdown, formatDate, formatDateTime, giftAmountValid, GIFT_MAX_CENTS, GIFT_MIN_CENTS, parseMoneyInput, pointsValueCents, secondsLeft, stampProgress, voucherLabel } from "../lib/format";
import { navigate } from "../lib/useRoute";
import type { WalletTab } from "../lib/router";
import type { GiftCard, LoyaltyCard, Plan, SurplusClaim, SurplusOffer, Subscription, Voucher } from "../lib/types";
import { Badge } from "../components/Badge";
import { PaymentFields, defaultPayment, type PaymentValue } from "../components/PaymentFields";
import { Sheet } from "../components/Sheet";
import { useToast } from "../components/Toast";
import { CopyButton, Empty, Field, LoginPrompt, Notice, QueryState, Section } from "../components/ui";

const TABS: { id: WalletTab; label: string }[] = [{ id: "rewards", label: "Rewards" }, { id: "gift", label: "Gift cards" }, { id: "subs", label: "Meal plans" }, { id: "deals", label: "Deals" }];

export function WalletScreen({ tab }: { tab: WalletTab }) {
  const { user, requireAuth } = useAuth();
  return (
    <div className="grid">
      <h1>Wallet</h1>
      <div className="seg" role="tablist" aria-label="Wallet sections">
        {TABS.map((t) => <button key={t.id} role="tab" aria-selected={tab === t.id} className={tab === t.id ? "on" : ""} onClick={() => navigate({ name: "wallet", tab: t.id })}>{t.label}</button>)}
      </div>
      {tab === "deals" ? <Deals /> : !user ? <LoginPrompt what="your wallet" onLogin={() => void requireAuth().catch(() => {})} /> : tab === "rewards" ? <Rewards /> : tab === "gift" ? <MyGiftCards /> : <MySubs />}
    </div>
  );
}

function Rewards() {
  const cards = useQuery<LoyaltyCard[]>(() => api.get("/customer/loyalty"), [], { auth: true });
  const vouchers = useQuery<Voucher[]>(() => api.get("/customer/vouchers"), [], { auth: true });
  const pp = useQuery<{ points: number; value_cents: number }>(() => api.get("/customer/platform-points"), [], { auth: true });
  const ref = useQuery<{ code: string }>(() => api.get("/customer/referral"), [], { auth: true });
  return (
    <>
      {pp.data && pp.data.points > 0 && <div className="card"><strong>Platform points</strong><div className="bigcode">{pp.data.points}</div><span className="muted">worth {formatMoney(pp.data.value_cents)} at any participating restaurant</span></div>}
      <Section title="Loyalty cards">
        <QueryState loading={cards.loading} error={cards.error} onRetry={cards.reload} />
        {!cards.loading && !cards.error && ((cards.data ?? []).length === 0 ? <Empty title="No loyalty cards yet">Ask the cashier to link your account when you pay.</Empty> : (cards.data ?? []).map((c) => {
          const s = stampProgress(c.stamps, c.stamp_target);
          return (
            <div key={c.merchant_id} className="card grid">
              <div className="row"><strong>{c.restaurant}</strong><span className="spacer" /><Badge tone="gold">{c.tier}</Badge></div>
              <div>{c.points} points <span className="muted">· worth {formatMoney(pointsValueCents(c.points, c.point_value_cents))}</span></div>
              {c.stamp_target > 0 && <div><div className="progress" role="progressbar" aria-valuemin={0} aria-valuemax={s.target} aria-valuenow={s.count} aria-label="Stamps"><span style={{ width: `${s.pct}%` }} /></div><span className="small muted">{s.count}/{s.target} stamps{s.remaining > 0 ? ` · ${s.remaining} to go` : ""}</span></div>}
            </div>);
        }))}
      </Section>
      <Section title="Vouchers">
        {(vouchers.data ?? []).length === 0 ? <Empty title="No vouchers">Vouchers from restaurants appear here.</Empty> : (vouchers.data ?? []).map((v) => (
          <div key={v.code} className="card grid">
            <div className="row"><strong>{v.restaurant}</strong><span className="spacer" /><Badge tone="green">{voucherLabel(v.kind, v.value)}</Badge></div>
            <div className="row gap"><code className="bigcode small-code">{v.code}</code><CopyButton text={v.code} /></div>
            <span className="muted small">{v.description}{v.min_spend_cents > 0 ? ` · min spend ${formatMoney(v.min_spend_cents)}` : ""}{v.expires_at ? ` · expires ${formatDate(v.expires_at)}` : ""}. Show this code to the cashier.</span>
          </div>))}
      </Section>
      {ref.data && <Section title="Refer a friend"><div className="card grid"><span className="muted">Share your code. When a friend you refer pays for their first order at a participating restaurant, you earn bonus points.</span><div className="row gap"><code className="bigcode small-code">{ref.data.code}</code><CopyButton text={ref.data.code} /></div></div></Section>}
    </>
  );
}

function MyGiftCards() {
  const q = useQuery<GiftCard[]>(() => api.get("/customer/gift-cards"), [], { auth: true });
  const [code, setCode] = useState("");
  const { busy, error, run } = useAction();
  const [bal, setBal] = useState<{ restaurant: string; balance_cents: number; status: string; expires_at: string | null } | null>(null);
  return (
    <>
      <Section title="Check a gift card balance">
        <form className="row gap" onSubmit={(e) => { e.preventDefault(); void run(async () => setBal(await api.post("/public/gift-cards/balance", { code }))); }}>
          <input value={code} onChange={(e) => setCode(e.target.value)} placeholder="XXXX-XXXX-XXXX-XXXX" aria-label="Gift card code" style={{ flex: 1 }} autoComplete="off" />
          <button disabled={busy || code.trim().length < 8}>Check</button>
        </form>
        {error && <Notice kind="error">{error}</Notice>}
        {bal && <Notice kind={bal.status === "active" ? "ok" : "warn"}>{bal.restaurant}: <b>{formatMoney(bal.balance_cents)}</b> ({bal.status}){bal.expires_at ? ` · expires ${formatDate(bal.expires_at)}` : ""}</Notice>}
      </Section>
      <Section title="Gift cards I bought">
        <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
        {!q.loading && !q.error && ((q.data ?? []).length === 0 ? <Empty title="No gift cards">Open a restaurant to buy one.</Empty> : (q.data ?? []).map((g) => (
          <div key={g.id} className="card grid">
            <div className="row"><strong>{g.restaurant}</strong><span className="spacer" /><Badge tone={g.status === "active" ? "green" : "neutral"}>{g.status}</Badge></div>
            <span>Balance {formatMoney(g.balance_cents)} of {formatMoney(g.initial_cents)} · ends in <b>{g.code_last4}</b></span>
            <span className="muted small">For your security the full code is only shown once, when you buy.</span>
          </div>)))}
      </Section>
    </>
  );
}

export function GiftCardBuy({ branchId, restaurantName }: { branchId: string; restaurantName: string }) {
  const { guard } = useAuth();
  const [amount, setAmount] = useState("50");
  const [recipient, setRecipient] = useState("");
  const [message, setMessage] = useState("");
  const [pay, setPay] = useState<PaymentValue>(defaultPayment);
  const [attempt] = useState(() => createAttempt(newId));
  const { busy, error, run } = useAction();
  const [bought, setBought] = useState<{ code: string; amount_cents: number } | null>(null);
  const cents = parseMoneyInput(amount);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!giftAmountValid(cents)) return;
    const id = attempt.idFor(`${branchId}|${cents}|${pay.method}`);
    const r = await run(() => guard(() => api.post<{ code: string; amount_cents: number }>(`/public/restaurants/${branchId}/gift-cards`, { id, amount_cents: cents, method: pay.method, reference: pay.reference || undefined, recipient_name: recipient, message })));
    if (r) { attempt.reset(); setBought(r); }
  }
  if (bought) return (
    <div className="grid">
      <Notice kind="ok">Gift card for {restaurantName} — {formatMoney(bought.amount_cents)}</Notice>
      <div className="card grid center-text"><span className="muted">Gift card code — copy it now</span><code className="bigcode small-code">{bought.code}</code><CopyButton text={bought.code} label="Copy code" />
        <span className="small muted">This code is shown only once. Anyone with it can spend the balance, so share it carefully.</span></div>
    </div>);
  return (
    <form className="grid" onSubmit={submit}>
      <Notice kind="info">Gift cards for {restaurantName} can be spent on food and drinks there. Valid for 2 years.</Notice>
      <Field label="Amount (RM)" hint={`${formatMoney(GIFT_MIN_CENTS)} – ${formatMoney(GIFT_MAX_CENTS)}`}><input required inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} /></Field>
      <div className="chips">{[30, 50, 100, 200].map((n) => <button type="button" key={n} className="chip" onClick={() => setAmount(String(n))}>RM{n}</button>)}</div>
      <Field label="For (optional)"><input value={recipient} onChange={(e) => setRecipient(e.target.value)} maxLength={100} /></Field>
      <Field label="Message (optional)"><textarea rows={2} value={message} onChange={(e) => setMessage(e.target.value)} maxLength={300} /></Field>
      <PaymentFields value={pay} onChange={setPay} />
      {error && <Notice kind="error">{error}</Notice>}
      <button className="primary" disabled={busy || !giftAmountValid(cents)}>{busy ? "Processing…" : cents ? `Pay ${formatMoney(cents)}` : "Buy"}</button>
    </form>
  );
}

function MySubs() {
  const q = useQuery<Subscription[]>(() => api.get("/customer/subscriptions"), [], { auth: true });
  const [redeem, setRedeem] = useState<Subscription | null>(null);
  const { busy, run } = useAction();
  const toast = useToast();
  return (
    <>
      <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
      {!q.loading && !q.error && ((q.data ?? []).length === 0 ? <Empty title="No meal plans">Open a restaurant to see its subscriptions.</Empty> : (q.data ?? []).map((s) => (
        <div key={s.id} className="card grid">
          <div className="row"><strong>{s.restaurant}</strong><span className="spacer" /><Badge tone={s.status === "active" ? "green" : "neutral"}>{s.status}</Badge></div>
          <span>{s.plan} · <b>{s.credits}</b> meal{s.credits === 1 ? "" : "s"} left · each up to {formatMoney(s.max_meal_value_cents)}</span>
          <span className="muted small">Current period ends {formatDate(s.period_end)}. Unused meals do not roll over.</span>
          <div className="row gap">
            <button className="primary" disabled={s.status !== "active" || s.credits <= 0} onClick={() => setRedeem(s)}>Use a meal</button>
            {s.status !== "cancelled" && <button disabled={busy} onClick={() => confirm("Cancel this plan? You can keep using your remaining meals until the period ends.") && run(async () => { await api.post(`/customer/subscriptions/${s.id}/cancel`); toast.show("Plan cancelled"); await q.reload(); })}>Cancel</button>}
          </div>
        </div>)))}
      {redeem && <RedeemSheet s={redeem} onClose={() => { setRedeem(null); void q.reload(); }} />}
    </>
  );
}

function RedeemSheet({ s, onClose }: { s: Subscription; onClose: () => void }) {
  const [code, setCode] = useState<{ code: string; expiresAt: number } | null>(null);
  const { busy, error, run } = useAction();
  const now = useNow(500);
  const left = code ? secondsLeft(code.expiresAt, now) : 0;
  const gen = () => run(async () => { const r = await api.post<{ code: string; expires_in_seconds: number }>(`/customer/subscriptions/${s.id}/redeem-token`); setCode({ code: r.code, expiresAt: Date.now() + r.expires_in_seconds * 1000 }); });
  useEffect(() => { void gen(); }, []); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <Sheet title="Show this code to the cashier" onClose={onClose}>
      <div className="grid center-text">
        {code && left > 0 ? <><div className="bigcode">{code.code}</div><Badge tone="amber">Expires in {formatCountdown(left)}</Badge></> : code ? <Notice kind="warn">This code has expired.</Notice> : null}
        {error && <Notice kind="error">{error}</Notice>}
        <span className="muted small">{s.restaurant} · {s.plan}. The code works once and proves you are at the till.</span>
        {(!code || left <= 0) && <button className="primary" disabled={busy} onClick={gen}>{busy ? "…" : "Get a new code"}</button>}
        <button onClick={onClose}>Done</button>
      </div>
    </Sheet>
  );
}

export function PlansList({ branchId, restaurantName }: { branchId: string; restaurantName: string }) {
  const { guard } = useAuth();
  const q = useQuery<Plan[]>(() => retryAnon(() => api.get(`/public/restaurants/${branchId}/subscription-plans`)), [branchId]);
  const [pick, setPick] = useState<Plan | null>(null);
  const [pay, setPay] = useState<PaymentValue>(defaultPayment);
  const [attempt] = useState(() => createAttempt(newId));
  const { busy, error, run } = useAction();
  const toast = useToast();
  async function buy() {
    if (!pick) return;
    const id = attempt.idFor(`${pick.id}|${pay.method}`);
    const r = await run(() => guard(() => api.post(`/public/subscription-plans/${pick.id}/subscribe`, { id, method: pay.method, reference: pay.reference || undefined })));
    if (r) { attempt.reset(); toast.show("Subscribed!"); setPick(null); navigate({ name: "wallet", tab: "subs" }); }
  }
  return (
    <div className="grid">
      <QueryState loading={q.loading} error={q.error} onRetry={q.reload} />
      {!q.loading && !q.error && ((q.data ?? []).length === 0 ? <Empty title="No meal plans">{restaurantName} has no subscriptions right now.</Empty> : (q.data ?? []).map((p) => (
        <div key={p.id} className="card grid">
          <strong>{p.name}</strong>
          <span>{formatMoney(p.price_cents)} every {p.period_days} days · {p.meals_per_period} meals, each up to {formatMoney(p.max_meal_value_cents)}</span>
          <button className="primary" onClick={() => setPick(p)}>Subscribe</button>
        </div>)))}
      {pick && <Sheet title={`Subscribe to ${pick.name}`} onClose={() => setPick(null)}>
        <div className="grid">
          <Notice kind="info">You are charged {formatMoney(pick.price_cents)} now and every {pick.period_days} days until you cancel. Unused meals expire at the end of each period.</Notice>
          <PaymentFields value={pay} onChange={setPay} />
          {error && <Notice kind="error">{error}</Notice>}
          <button className="primary" disabled={busy} onClick={buy}>{busy ? "Processing…" : `Pay ${formatMoney(pick.price_cents)}`}</button>
        </div>
      </Sheet>}
    </div>
  );
}

function Deals() {
  const { guard, user } = useAuth();
  const offers = useQuery<SurplusOffer[]>(() => retryAnon(() => api.get("/public/surplus")), []);
  const claims = useQuery<SurplusClaim[]>(() => api.get("/customer/surplus/claims"), [], { auth: true });
  const [pick, setPick] = useState<SurplusOffer | null>(null);
  const [qty, setQty] = useState(1);
  const [pay, setPay] = useState<PaymentValue>(defaultPayment);
  const [attempt] = useState(() => createAttempt(newId));
  const { busy, error, run } = useAction();
  const toast = useToast();
  async function claim() {
    if (!pick) return;
    const id = attempt.idFor(`${pick.id}|${qty}|${pay.method}`);
    const r = await run(() => guard(() => api.post<{ pickup_code: string }>(`/customer/surplus/${pick.id}/claim`, { id, qty, method: pay.method, reference: pay.reference || undefined })));
    if (r) { attempt.reset(); toast.show(`Reserved! Pickup code ${r.pickup_code}`); setPick(null); await Promise.all([offers.reload(), claims.reload()]); }
  }
  return (
    <>
      <Notice kind="info">Surplus-food deals: end-of-day food at a discount, paid now and collected during the pickup window. Unclaimed portions are refunded automatically.</Notice>
      <Section title="Available now">
        <QueryState loading={offers.loading} error={offers.error} onRetry={offers.reload} />
        {!offers.loading && !offers.error && ((offers.data ?? []).length === 0 ? <Empty title="No deals right now">Check back later in the day.</Empty> : (offers.data ?? []).map((o) => (
          <div key={o.id} className="card grid">
            <div className="row"><strong>{o.title}</strong><span className="spacer" /><span><s className="muted">{formatMoney(o.original_cents)}</s> <b>{formatMoney(o.price_cents)}</b></span></div>
            <span className="muted">{o.restaurant} · pickup {formatTime2(o.pickup_from)}–{formatTime2(o.pickup_until)} · {o.qty_left} left</span>
            {o.description && <span className="small">{o.description}</span>}
            <button className="primary" onClick={() => { setQty(1); setPick(o); }}>Reserve</button>
          </div>)))}
      </Section>
      {user && <Section title="My reservations">
        {(claims.data ?? []).length === 0 ? <Empty title="Nothing reserved" /> : (claims.data ?? []).map((c) => (
          <div key={c.id} className="card grid">
            <div className="row"><strong>{c.title}</strong><span className="spacer" /><Badge tone={c.status === "reserved" ? "blue" : "neutral"}>{c.status}</Badge></div>
            <span className="muted">{c.restaurant} · {c.qty} × · {formatMoney(c.amount_cents)} · pickup until {formatDateTime(c.pickup_until)}</span>
            {c.status === "reserved" && <><div className="bigcode">{c.pickup_code}</div><span className="small muted">Show this code at pickup.</span>
              <button disabled={busy} onClick={() => confirm("Cancel and get a refund?") && run(async () => { await api.post(`/customer/surplus/claims/${c.id}/cancel`); toast.show("Refunded"); await Promise.all([claims.reload(), offers.reload()]); })}>Cancel</button></>}
          </div>))}
      </Section>}
      {pick && <Sheet title={pick.title} onClose={() => setPick(null)}>
        <div className="grid">
          <Field label="Portions"><select value={qty} onChange={(e) => setQty(+e.target.value)}>{Array.from({ length: Math.min(5, pick.qty_left) }, (_, i) => i + 1).map((n) => <option key={n}>{n}</option>)}</select></Field>
          <PaymentFields value={pay} onChange={setPay} />
          {error && <Notice kind="error">{error}</Notice>}
          <button className="primary" disabled={busy} onClick={claim}>{busy ? "Processing…" : `Pay ${formatMoney(pick.price_cents * qty)}`}</button>
        </div>
      </Sheet>}
    </>
  );
}

const formatTime2 = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
