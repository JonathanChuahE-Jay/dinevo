import type { GuestOrder } from "../lib/types";
import { statusInfo } from "../lib/order";

const STEPS = ["Received", "Preparing", "Ready", "Served"];

/** Live kitchen status. The wrapper is aria-live so changes are announced. */
export function StatusBanner({ order }: { order: GuestOrder | null }) {
  if (!order || order.status === "draft") return <div aria-live="polite" className="qr-live" />;
  const s = statusInfo(order.status);
  return (
    <div className="qr-live" aria-live="polite" aria-atomic="true">
      <section className={`qr-status ${s.tone}`} aria-label="Order status">
        <div className="qr-status-top">
          <strong>{s.label}</strong>
          {order.order_no != null && order.order_no !== "" ? <span className="qr-sub">Order #{order.order_no}</span> : null}
        </div>
        <p>{s.detail}</p>
        {s.step > 0 ? (
          <ol className="qr-steps" aria-hidden="true">
            {STEPS.map((l, i) => <li key={l} className={i + 1 <= s.step ? "done" : ""}>{l}</li>)}
          </ol>
        ) : null}
      </section>
    </div>
  );
}
