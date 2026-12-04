import { formatMoney } from "@ros/api-client";
import type { GuestOrder } from "../lib/types";
import { isDead, isDraft, itemCount, liveLines, statusInfo } from "../lib/order";
import { Modal } from "./Modal";
import { Totals } from "./Totals";
import { StatusBanner } from "./StatusBanner";
import { useAction } from "../lib/useAction";

export function CartSheet({ order, currency, taxLabel, acceptingOrders, onClose, onRemove, onSubmit, onAddMore, onPay }: {
  order: GuestOrder | null; currency: string; taxLabel: string; acceptingOrders: boolean;
  onClose: () => void;
  onRemove: (lineId: string) => Promise<void>;
  onSubmit: () => Promise<void>;
  onAddMore: () => void;
  onPay: () => void;
}) {
  const send = useAction();
  const rm = useAction();
  const lines = liveLines(order);
  const draft = isDraft(order);
  const count = itemCount(order);
  const dead = isDead(order?.status);
  const f = (c: number) => formatMoney(c, currency);

  return (
    <Modal
      title={draft ? "Table order" : "Your order"}
      onClose={onClose}
      footer={
        <div className="qr-foot-stack">
          {send.error ? <p className="qr-error" role="alert">{send.error}</p> : null}
          {draft ? (
            <button type="button" className="qr-btn primary" disabled={count === 0 || send.busy || !acceptingOrders} onClick={() => send.run(onSubmit)}>
              {send.busy ? "Sending…" : "Send to kitchen"}
            </button>
          ) : !dead ? (
            <div className="qr-foot-row">
              <button type="button" className="qr-btn qr-grow" onClick={onAddMore}>Add more items</button>
              <button type="button" className="qr-btn primary qr-grow" onClick={onPay}>{order && order.balance_cents === 0 ? "View payment" : "Pay bill"}</button>
            </div>
          ) : null}
        </div>
      }
    >
      <p className="qr-sub">Everyone at this table sees and shares the same order.</p>
      {order && !draft ? <StatusBanner order={order} /> : null}
      {!draft && !dead ? (
        <p className="qr-banner info" role="note">Your order is with the kitchen. Items you add now are sent to the kitchen immediately. To remove or change an item, please ask staff.</p>
      ) : null}
      {order && dead ? <p className="qr-banner error" role="alert">{statusInfo(order.status).detail}</p> : null}
      {draft && !acceptingOrders ? <p className="qr-banner warn" role="alert">The restaurant is not accepting orders right now. Please ask staff.</p> : null}
      {rm.error ? <p className="qr-error" role="alert">{rm.error}</p> : null}

      {lines.length === 0 ? (
        <p className="qr-empty">Nothing here yet. Add something from the menu.</p>
      ) : (
        <ul className="qr-lines" aria-label="Order items">
          {lines.map((l) => (
            <li key={l.id} className="qr-line">
              <div className="qr-line-main">
                <p className="qr-line-name"><span className="qr-qty">{l.qty}×</span> {l.name}{l.variant_name ? ` (${l.variant_name})` : ""}</p>
                {l.modifiers.length > 0 ? <p className="qr-sub">{l.modifiers.map((m) => m.name).join(", ")}</p> : null}
                {l.note ? <p className="qr-sub">Note: {l.note}</p> : null}
                {!draft && l.status ? <p className="qr-sub">Status: {l.status}</p> : null}
              </div>
              <div className="qr-line-side">
                <span className="qr-line-price">{f(l.line_total_cents)}</span>
                {draft ? (
                  <button type="button" className="qr-btn small" disabled={rm.busy} onClick={() => rm.run(() => onRemove(l.id))} aria-label={`Remove ${l.name}`}>Remove</button>
                ) : null}
              </div>
            </li>
          ))}
        </ul>
      )}

      {order && lines.length > 0 ? <Totals order={order} taxLabel={taxLabel} currency={currency} showPaid={!draft && order.paid_cents > 0} /> : null}
    </Modal>
  );
}
