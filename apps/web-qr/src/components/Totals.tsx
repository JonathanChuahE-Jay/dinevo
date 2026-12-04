import { formatMoney } from "@ros/api-client";
import type { GuestOrder } from "../lib/types";

export function Totals({ order, taxLabel, currency, showPaid }: { order: GuestOrder; taxLabel: string; currency: string; showPaid?: boolean }) {
  const f = (c: number) => formatMoney(c, currency);
  return (
    <dl className="qr-totals">
      <div><dt>Subtotal</dt><dd>{f(order.subtotal_cents)}</dd></div>
      {order.discount_cents ? <div><dt>Discount</dt><dd>-{f(Math.abs(order.discount_cents))}</dd></div> : null}
      <div><dt>Service charge</dt><dd>{f(order.service_charge_cents)}</dd></div>
      <div><dt>{taxLabel || "Tax"}</dt><dd>{f(order.tax_cents)}</dd></div>
      {order.rounding_cents ? <div><dt>Rounding</dt><dd>{f(order.rounding_cents)}</dd></div> : null}
      <div className="total"><dt>Total</dt><dd>{f(order.total_cents)}</dd></div>
      {showPaid ? (
        <>
          <div><dt>Paid</dt><dd>{f(order.paid_cents)}</dd></div>
          <div className="total"><dt>Balance</dt><dd>{f(order.balance_cents)}</dd></div>
        </>
      ) : null}
    </dl>
  );
}
