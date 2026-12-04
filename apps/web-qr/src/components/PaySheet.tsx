import { Icon } from "@ros/ui";
import { useEffect, useMemo, useRef, useState } from "react";
import { formatMoney } from "@ros/api-client";
import type { GuestOrder, PayMethod } from "../lib/types";
import { Modal } from "./Modal";
import { Totals } from "./Totals";
import { useAction } from "../lib/useAction";
import { createSplits, pay } from "../lib/guestApi";
import { PaymentAttempt } from "../lib/paymentAttempt";
import { MAX_WAYS, MIN_WAYS, centsToInput, clampWays, equalShares, parseAmounts, remainingCents, validateCustomSplit } from "../lib/split";

const METHODS: { id: PayMethod; label: string }[] = [
  { id: "card", label: "Card" },
  { id: "duitnow_qr", label: "DuitNow QR" },
  { id: "ewallet", label: "E-wallet" },
  { id: "fpx", label: "FPX" },
];

type Mode = "full" | "equal" | "custom";
type Result = { kind: "ok"; text: string } | { kind: "fail"; text: string } | null;

export function PaySheet({ secret, order, currency, taxLabel, onClose, onOrder }: {
  secret: string; order: GuestOrder; currency: string; taxLabel: string;
  onClose: () => void;
  onOrder: (o: GuestOrder) => void;
}) {
  const f = (c: number) => formatMoney(c, currency);
  const [method, setMethod] = useState<PayMethod>("card");
  const [mode, setMode] = useState<Mode>("full");
  const [ways, setWays] = useState(2);
  const [custom, setCustom] = useState<string[]>(() => equalShares(order.balance_cents, 2).map(centsToInput));
  const [result, setResult] = useState<Result>(null);
  const [changing, setChanging] = useState(false);
  const attempt = useRef(new PaymentAttempt());
  const payAct = useAction();
  const splitAct = useAction();
  const resultRef = useRef<HTMLDivElement>(null);

  const splits = order.splits ?? [];
  const anyPaid = splits.some((s) => s.paid);
  const paidInFull = order.balance_cents <= 0;
  const showSplitControls = !anyPaid && (splits.length === 0 || changing);
  const busy = payAct.busy || splitAct.busy;

  useEffect(() => { if (result) resultRef.current?.focus(); }, [result]);

  const parsed = useMemo(() => parseAmounts(custom), [custom]);
  const remaining = remainingCents(order.balance_cents, parsed);
  const customProblem = validateCustomSplit(order.balance_cents, parsed);
  const equalPreview = useMemo(() => equalShares(order.balance_cents, ways), [order.balance_cents, ways]);

  async function doPay(opts: { split_id?: string; amount_cents?: number }) {
    setResult(null);
    const key = PaymentAttempt.keyOf(opts.split_id, method, opts.amount_cents);
    const id = attempt.current.idFor(key);
    const r = await payAct.run(async () => {
      const body: Parameters<typeof pay>[1] = { id, method };
      if (opts.split_id) body.split_id = opts.split_id;
      if (opts.amount_cents !== undefined) body.amount_cents = opts.amount_cents;
      return pay(secret, body);
    });
    if (!r) {
      // Network or server error: the idempotency id is kept so a retry cannot double charge.
      return;
    }
    // Definitive answer from the server: the next attempt must use a new id.
    attempt.current.reset();
    onOrder(r.order);
    if (r.payment_status === "captured") {
      setResult({ kind: "ok", text: r.order.balance_cents <= 0 ? "Payment successful. The bill is paid in full. Thank you!" : "Payment successful. Thank you!" });
    } else {
      setResult({ kind: "fail", text: `Payment failed: ${r.failure || "the payment was declined"}. You have not been charged. Please try again or choose another method.` });
    }
  }

  async function makeSplit(req: Parameters<typeof createSplits>[1]) {
    setResult(null);
    const o = await splitAct.run(() => createSplits(secret, req));
    if (o) { onOrder(o); setChanging(false); setMode("full"); }
  }

  const err = payAct.error || splitAct.error;

  return (
    <Modal title="Pay bill" onClose={onClose} footer={<button type="button" className="qr-btn" onClick={onClose}>Close</button>}>
      <div ref={resultRef} tabIndex={-1} className="qr-live" aria-live="assertive" aria-atomic="true">
        {result ? <p className={`qr-banner ${result.kind === "ok" ? "ok" : "error"}`} role={result.kind === "ok" ? "status" : "alert"}>{result.text}</p> : null}
      </div>
      {payAct.busy ? <p className="qr-banner info" role="status">Processing payment… please don’t close this page.</p> : null}
      {err ? (
        <p className="qr-error" role="alert">
          {err}
          {payAct.error ? " If you were unsure, tapping pay again is safe — you will not be charged twice." : ""}
        </p>
      ) : null}

      <Totals order={order} taxLabel={taxLabel} currency={currency} showPaid />

      {paidInFull ? (
        <p className="qr-paid-full" role="status"><Icon name="check" size={22} /> Paid in full</p>
      ) : (
        <>
          <fieldset className="qr-fieldset" disabled={busy}>
            <legend>Payment method</legend>
            <div className="qr-methods">
              {METHODS.map((m) => (
                <label key={m.id} className={`qr-method ${method === m.id ? "on" : ""}`}>
                  <input type="radio" name="method" checked={method === m.id} onChange={() => setMethod(m.id)} />
                  <span>{m.label}</span>
                </label>
              ))}
            </div>
          </fieldset>

          {splits.length > 0 ? (
            <section aria-label="Shares">
              <h3>Split shares</h3>
              <ul className="qr-shares">
                {splits.map((s) => (
                  <li key={s.id} className="qr-share">
                    <span className="qr-share-main"><strong>{s.label}</strong> <span>{f(s.amount_cents)}</span></span>
                    {s.paid ? (
                      <span className="tag ok qr-paid">Paid</span>
                    ) : (
                      <button type="button" className="qr-btn primary" disabled={busy} onClick={() => doPay({ split_id: s.id })} aria-label={`Pay this share, ${s.label}, ${f(s.amount_cents)}`}>
                        {payAct.busy ? "Processing…" : "Pay this share"}
                      </button>
                    )}
                  </li>
                ))}
              </ul>
              {anyPaid ? (
                <p className="qr-sub">Shares are locked once someone has paid. To change the split, please ask staff.</p>
              ) : !changing ? (
                <button type="button" className="qr-link" onClick={() => setChanging(true)}>Change split</button>
              ) : null}
            </section>
          ) : null}

          {showSplitControls ? (
            <>
              <div className="qr-tabs" role="tablist" aria-label="How to pay">
                {([["full", "Pay full balance"], ["equal", "Split equally"], ["custom", "Custom split"]] as [Mode, string][]).map(([m, l]) => (
                  <button key={m} type="button" role="tab" aria-selected={mode === m} className={`qr-tab ${mode === m ? "on" : ""}`} onClick={() => setMode(m)} disabled={busy}>{l}</button>
                ))}
              </div>

              {mode === "full" ? (
                <div className="qr-panel" role="tabpanel">
                  {splits.length === 0 ? <p className="qr-sub">Pay the whole remaining balance yourself.</p> : null}
                  <button type="button" className="qr-btn primary" disabled={busy} onClick={() => doPay({})}>
                    {payAct.busy ? "Processing…" : `Pay ${f(order.balance_cents)}`}
                  </button>
                </div>
              ) : null}

              {mode === "equal" ? (
                <div className="qr-panel" role="tabpanel">
                  <label className="qr-field">
                    <span>Split between how many people? ({MIN_WAYS}–{MAX_WAYS})</span>
                    <div className="qr-stepper" role="group" aria-label="Number of people">
                      <button type="button" className="qr-icon-btn" onClick={() => setWays((w) => clampWays(w - 1))} disabled={ways <= MIN_WAYS} aria-label="Fewer people"><Icon name="minus" size={20} /></button>
                      <output aria-live="polite">{ways}</output>
                      <button type="button" className="qr-icon-btn" onClick={() => setWays((w) => clampWays(w + 1))} disabled={ways >= MAX_WAYS} aria-label="More people"><Icon name="plus" size={20} /></button>
                    </div>
                  </label>
                  <p className="qr-sub">About {f(equalPreview[equalPreview.length - 1])}{equalPreview[0] !== equalPreview[equalPreview.length - 1] ? ` to ${f(equalPreview[0])}` : ""} each.</p>
                  <button type="button" className="qr-btn primary" disabled={busy} onClick={() => makeSplit({ mode: "equal", ways })}>
                    {splitAct.busy ? "Splitting…" : `Split ${ways} ways`}
                  </button>
                </div>
              ) : null}

              {mode === "custom" ? (
                <div className="qr-panel" role="tabpanel">
                  <ul className="qr-custom">
                    {custom.map((v, i) => (
                      <li key={i} className="qr-custom-row">
                        <label className="qr-field qr-grow">
                          <span>Share {i + 1} ({currency === "MYR" ? "RM" : currency})</span>
                          <input inputMode="decimal" value={v} onChange={(e) => setCustom((c) => c.map((x, j) => (j === i ? e.target.value : x)))} aria-invalid={parsed[i] === null} />
                        </label>
                        {custom.length > MIN_WAYS ? (
                          <button type="button" className="qr-icon-btn" onClick={() => setCustom((c) => c.filter((_, j) => j !== i))} aria-label={`Remove share ${i + 1}`}><Icon name="close" size={18} /></button>
                        ) : null}
                      </li>
                    ))}
                  </ul>
                  <div className="qr-foot-row">
                    <button type="button" className="qr-btn" disabled={custom.length >= MAX_WAYS} onClick={() => setCustom((c) => [...c, remaining > 0 ? centsToInput(remaining) : "0.00"])}>Add share</button>
                    <button type="button" className="qr-btn" onClick={() => setCustom(equalShares(order.balance_cents, custom.length).map(centsToInput))}>Reset equally</button>
                  </div>
                  <p className={`qr-remaining ${remaining === 0 ? "ok" : "bad"}`} role="status" aria-live="polite">
                    {remaining === 0 ? <>All allocated <Icon name="check" size={16} /></> : remaining > 0 ? `Remaining to allocate: ${f(remaining)}` : `Over by ${f(-remaining)}`}
                  </p>
                  {customProblem && remaining !== 0 ? <p className="qr-sub">{customProblem}</p> : null}
                  <button type="button" className="qr-btn primary" disabled={busy || !!customProblem} onClick={() => makeSplit({ mode: "custom", amounts_cents: parsed.map((x) => x ?? 0) })}>
                    {splitAct.busy ? "Splitting…" : "Create shares"}
                  </button>
                </div>
              ) : null}

              {changing ? <button type="button" className="qr-link" onClick={() => setChanging(false)}>Cancel changing split</button> : null}
            </>
          ) : splits.length > 0 ? (
            <div className="qr-panel">
              <button type="button" className="qr-btn" disabled={busy} onClick={() => doPay({})}>
                {payAct.busy ? "Processing…" : `Pay entire remaining ${f(order.balance_cents)}`}
              </button>
            </div>
          ) : null}
        </>
      )}
    </Modal>
  );
}
