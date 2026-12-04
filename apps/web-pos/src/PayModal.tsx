import { useState } from "react";
import { formatMoney, parseMoney } from "@ros/api-client";
import { Banner, Modal, errMsg, useAction } from "@ros/ui";
import type { LocalOrder, PosStore } from "./store";

const RM = (c: number) => formatMoney(c);
const METHODS: { id: string; label: string }[] = [
  { id: "cash", label: "Cash" }, { id: "card", label: "Card" }, { id: "duitnow_qr", label: "DuitNow QR" }, { id: "ewallet", label: "E-wallet" },
];

export function PayModal({ store, order, onClose }: { store: PosStore; order: LocalOrder; onClose: () => void }) {
  const paid = order.payments.reduce((a, p) => a + p.amountCents, 0);
  const balance = Math.max(0, order.totals.total - paid);
  const [method, setMethod] = useState("cash");
  const [amount, setAmount] = useState((balance / 100).toFixed(2));
  const [tendered, setTendered] = useState("");
  const [ref, setRef] = useState("");
  const { busy, error, run } = useAction();
  const [receipt, setReceipt] = useState<string | null>(null);
  const online = store.getSnapshot().online;

  const amt = parseMoney(amount) ?? 0;
  const ten = parseMoney(tendered);
  const change = method === "cash" && ten != null && ten >= amt ? ten - amt : 0;
  const done = balance === 0;

  // Online-only methods cannot be confirmed without the gateway; refuse them while offline.
  const needsOnline = method !== "cash";
  const blocked = needsOnline && !online;

  async function submit() {
    await run(async () => {
      if (amt <= 0 || amt > balance) throw new Error("Amount must be between 0.01 and the balance due");
      if (method === "cash" && tendered && (ten == null || ten < amt)) throw new Error("Cash given is less than the amount");
      await store.pay(order.id, { method, amountCents: amt, tenderedCents: method === "cash" ? (tendered ? ten! : amt) : undefined, reference: ref });
      const left = balance - amt;
      setAmount((left / 100).toFixed(2)); setTendered("");
    });
  }

  async function showReceipt() {
    await run(async () => {
      try { setReceipt(await store.api.receiptText(order.id)); } catch { setReceipt(localReceipt(order)); }
    });
  }

  return (
    <Modal title={done ? "Paid" : "Take payment"} onClose={onClose}>
      <div className="grid">
        <div className="row"><span>Order {order.serverNo ? `#${order.serverNo}` : order.localRef}{order.tableName ? ` · Table ${order.tableName}` : ""}</span><span className="spacer" /><b>{RM(order.totals.total)}</b></div>
        {paid > 0 && <div className="row muted"><span>Paid so far</span><span className="spacer" /><span>{RM(paid)}</span></div>}
        {!done && <>
          <div className="big-amount">{RM(balance)}</div>
          <div className="seg" role="group" aria-label="Payment method">
            {METHODS.map((m) => <button key={m.id} aria-pressed={method === m.id} className={method === m.id ? "on" : ""} onClick={() => setMethod(m.id)}>{m.label}</button>)}
          </div>
          {blocked && <Banner kind="warn">You are offline. Only cash can be taken until the connection is back.</Banner>}
          <label>Amount<input inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} /></label>
          {method === "cash" ? (<>
            <label>Cash received<input inputMode="decimal" value={tendered} onChange={(e) => setTendered(e.target.value)} placeholder={(amt / 100).toFixed(2)} /></label>
            <div className="row gap wrap">{[amt, 1000, 2000, 5000, 10000].filter((v, i, a) => v >= amt && a.indexOf(v) === i).map((v) => <button key={v} onClick={() => setTendered((v / 100).toFixed(2))}>{RM(v)}</button>)}</div>
            {change > 0 && <div className="big-amount">Change {RM(change)}</div>}
          </>) : <label>Terminal / reference no.<input value={ref} onChange={(e) => setRef(e.target.value)} /></label>}
          {error && <Banner kind="error">{error}</Banner>}
          <button className="primary" disabled={busy || blocked} onClick={submit}>{busy ? "…" : `Take ${RM(amt)}`}</button>
        </>}
        {done && <Banner kind="ok">Payment complete{store.getSnapshot().pending > 0 ? " — will sync when online" : ""}.</Banner>}
        <div className="row gap">
          <button onClick={showReceipt} disabled={busy}>Receipt</button>
          <button onClick={async () => { await run(async () => { if (!store.getSnapshot().online) throw new Error("Printing needs a connection"); await store.api.printOrder(order.id); }); }}>Print</button>
          <span className="spacer" />
          <button className={done ? "primary" : ""} onClick={onClose}>{done ? "Done" : "Close"}</button>
        </div>
        {receipt && <pre className="card small" style={{ overflow: "auto", margin: 0 }}>{receipt}</pre>}
      </div>
    </Modal>
  );
}

/** Receipt shown when the server is unreachable. Totals are the till's own; the server's receipt is authoritative. */
function localReceipt(o: LocalOrder): string {
  const w = 40; const pad = (l: string, r: string) => l + " ".repeat(Math.max(1, w - l.length - r.length)) + r;
  const out = [`Order ${o.serverNo ? "#" + o.serverNo : o.localRef}  (provisional)`, "-".repeat(w)];
  for (const l of o.lines) out.push(pad(`${l.qty}x ${l.name}`, formatMoney(l.unitCents * l.qty)));
  out.push("-".repeat(w), pad("TOTAL", formatMoney(o.totals.total)));
  for (const p of o.payments) out.push(pad(p.method.toUpperCase(), formatMoney(p.amountCents)));
  return out.join("\n");
}
