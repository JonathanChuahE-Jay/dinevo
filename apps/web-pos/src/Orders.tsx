import { formatMoney } from "@ros/api-client";
import { Banner, Modal } from "@ros/ui";
import type { LocalOrder, PosStore, Snapshot } from "./store";

const RM = (c: number) => formatMoney(c);

export function OrdersPanel({ store, snap, onClose, onAdd, onPay }: { store: PosStore; snap: Snapshot; onClose: () => void; onAdd: (o: LocalOrder) => void; onPay: (o: LocalOrder) => void }) {
  const open = snap.open;
  return (
    <Modal title="Orders on this till" onClose={onClose} wide>
      <div className="grid">
        {snap.failed > 0 && <FailedOps store={store} />}
        {open.length === 0 && <p className="muted">No orders yet.</p>}
        <table>
          <thead><tr><th>#</th><th>Type</th><th>Items</th><th className="num">Total</th><th>Status</th><th /></tr></thead>
          <tbody>
            {open.map((o) => {
              const paid = o.payments.reduce((a, p) => a + p.amountCents, 0);
              return (
                <tr key={o.id}>
                  <td>{o.serverNo ? `#${o.serverNo}` : o.localRef}{o.needsReview && <span className="tag warn" title="A manager will review this order">review</span>}</td>
                  <td>{o.type.replace("_", " ")}{o.tableName ? ` · ${o.tableName}` : ""}</td>
                  <td className="small">{o.lines.map((l) => `${l.qty}× ${l.name}`).join(", ")}</td>
                  <td className="num">{RM(o.totals.total)}</td>
                  <td>{paid >= o.totals.total ? <span className="tag ok">paid</span> : paid > 0 ? <span className="tag warn">part paid</span> : <span className="tag">unpaid</span>}{!o.serverNo && o.created && <span className="tag warn">not synced</span>}</td>
                  <td className="right">
                    {paid < o.totals.total && <button className="primary" onClick={() => onPay(o)}>Pay</button>}{" "}
                    {o.status !== "closed" && paid < o.totals.total && <button onClick={() => onAdd(o)}>Add items</button>}
                    {paid >= o.totals.total && <button onClick={() => void store.dismissOrder(o.id)}>Clear</button>}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Modal>
  );
}

function FailedOps({ store }: { store: PosStore }) {
  return (
    <Banner kind="error">
      Some operations were rejected by the server and need a manager. They are kept on this device.
      <button className="link" onClick={async () => {
        const f = await store.outbox.failed();
        alert(f.map((o) => `${o.type}: ${o.failed?.message}`).join("\n"));
      }}>Show details</button>
    </Banner>
  );
}
