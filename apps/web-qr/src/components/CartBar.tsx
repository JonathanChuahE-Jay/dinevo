import { formatMoney } from "@ros/api-client";
import type { GuestOrder } from "../lib/types";
import { isDraft, itemCount } from "../lib/order";

export function CartBar({ order, currency, onOpen, onPay }: { order: GuestOrder | null; currency: string; onOpen: () => void; onPay: () => void }) {
  const n = itemCount(order);
  if (!order || n === 0) return null;
  const draft = isDraft(order);
  return (
    <div className="qr-cartbar">
      <button type="button" className="qr-btn primary qr-cartbtn" onClick={onOpen}>
        <span className="qr-cartcount" aria-hidden="true">{n}</span>
        <span className="qr-grow qr-left">{draft ? "View table order" : "View order"}<span className="qr-visually-count qr-sr"> ({n} {n === 1 ? "item" : "items"})</span></span>
        <span>{formatMoney(order.total_cents, currency)}</span>
      </button>
      {!draft ? <button type="button" className="qr-btn qr-paybtn" onClick={onPay}>Pay</button> : null}
    </div>
  );
}
