import { useEffect, useState } from "react";
import { formatMoney, parseMoney, type Shift, type ShiftSummary } from "@ros/api-client";
import { Banner, Modal, useAction } from "@ros/ui";
import { kv } from "@ros/offline";
import type { PosStore } from "./store";

const RM = (c: number) => formatMoney(c);

/** Current shift for this cashier; cached so the till still knows its shift offline. */
export function useShift(store: PosStore, branchId: string) {
  const [current, setCurrent] = useState<Shift | null>(null);
  const [loaded, setLoaded] = useState(false);
  const online = store.getSnapshot().online;
  useEffect(() => {
    let live = true;
    (async () => {
      const cached = await kv.get<Shift | null>(`shift:${branchId}`);
      if (live && cached) setCurrent(cached);
      if (online) {
        try {
          const r = await store.api.currentShift(branchId);
          if (live) { setCurrent(r.shift); await kv.set(`shift:${branchId}`, r.shift); }
        } catch { /* keep cached */ }
      }
      if (live) setLoaded(true);
    })();
    return () => { live = false; };
  }, [store, branchId, online]);
  return { current, loaded, set: async (s: Shift | null) => { setCurrent(s); await kv.set(`shift:${branchId}`, s); } };
}

export function ShiftPanel({ store, shift, branchId, onClose }: { store: PosStore; shift: ReturnType<typeof useShift>; branchId: string; onClose: () => void }) {
  const [float, setFloat] = useState("100.00");
  const [counted, setCounted] = useState("");
  const [note, setNote] = useState("");
  const [summary, setSummary] = useState<ShiftSummary | null>(null);
  const [closed, setClosed] = useState<ShiftSummary | null>(null);
  const { busy, error, run } = useAction();
  const cur = shift.current;
  const snap = store.getSnapshot();

  useEffect(() => { if (cur && snap.online) store.api.shiftSummary(cur.id).then(setSummary).catch(() => {}); }, [cur, snap.online, store]);

  if (closed) {
    const v = closed.shift.variance_cents ?? 0;
    return (
      <Modal title="Shift closed" onClose={onClose}>
        <div className="grid">
          <Row k="Sales" v={RM(closed.sales_cents)} /><Row k="Refunds" v={RM(-closed.refunds_cents)} /><Row k="Net" v={RM(closed.net_cents)} />
          <Row k="Expected cash in drawer" v={RM(closed.expected_cash_cents)} /><Row k="Counted" v={RM(closed.shift.counted_cash_cents ?? 0)} />
          <Banner kind={v === 0 ? "ok" : "warn"}>{v === 0 ? "Drawer balances." : v > 0 ? `Over by ${RM(v)}` : `Short by ${RM(-v)}`}</Banner>
          <button className="primary" onClick={onClose}>Done</button>
        </div>
      </Modal>
    );
  }
  return (
    <Modal title={cur ? "Current shift" : "Open shift"} onClose={onClose}>
      <div className="grid">
        {!cur && <>
          <p className="muted">Count the cash in the drawer and enter the opening float.</p>
          <label>Opening float (RM)<input inputMode="decimal" value={float} onChange={(e) => setFloat(e.target.value)} /></label>
          {!snap.online && <Banner kind="warn">Opening a shift needs a connection.</Banner>}
          {error && <Banner kind="error">{error}</Banner>}
          <button className="primary" disabled={busy || !snap.online} onClick={() => run(async () => {
            const f = parseMoney(float); if (f == null) throw new Error("Enter a valid amount");
            const s = await store.api.openShift(branchId, f); await shift.set(s); onClose();
          })}>Open shift</button>
        </>}
        {cur && <>
          <Row k="Opened" v={new Date(cur.opened_at).toLocaleString()} /><Row k="Opening float" v={RM(cur.opening_float_cents)} />
          {summary ? <>
            <Row k="Orders paid" v={String(summary.orders_count)} /><Row k="Sales" v={RM(summary.sales_cents)} /><Row k="Refunds" v={RM(-summary.refunds_cents)} />
            {Object.entries(summary.by_method).map(([m, v]) => <Row key={m} k={`· ${m.replace("_", " ")}`} v={RM(v)} />)}
            <Row k="Expected cash" v={RM(summary.expected_cash_cents)} />
          </> : <p className="muted">{snap.online ? "Loading…" : "Totals available when online."}</p>}
          {snap.pending > 0 && <Banner kind="warn">{snap.pending} sale(s) have not synced yet. Sync before closing so the drawer total is complete.</Banner>}
          <hr />
          <label>Cash counted in drawer (RM)<input inputMode="decimal" value={counted} onChange={(e) => setCounted(e.target.value)} /></label>
          <label>Note<input value={note} onChange={(e) => setNote(e.target.value)} /></label>
          {error && <Banner kind="error">{error}</Banner>}
          <button className="primary" disabled={busy || !snap.online || snap.pending > 0} onClick={() => run(async () => {
            const c = parseMoney(counted); if (c == null) throw new Error("Enter the counted cash");
            const r = await store.api.closeShift(cur.id, c, note); await shift.set(null); setClosed(r);
          })}>Close shift</button>
        </>}
      </div>
    </Modal>
  );
}
const Row = ({ k, v }: { k: string; v: string }) => <div className="row"><span className="muted">{k}</span><span className="spacer" /><b>{v}</b></div>;
