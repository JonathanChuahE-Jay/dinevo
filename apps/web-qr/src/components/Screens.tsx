import type { ReactNode } from "react";

export function Message({ title, children, action }: { title: string; children: ReactNode; action?: ReactNode }) {
  return (
    <main className="qr-center">
      <div className="qr-card qr-message">
        <h1>{title}</h1>
        <div>{children}</div>
        {action}
      </div>
    </main>
  );
}

export function Loading() {
  return (
    <main className="qr-center" aria-busy="true">
      <div className="qr-card qr-message" role="status">
        <div className="qr-spinner" aria-hidden="true" />
        <p>Loading menu…</p>
      </div>
    </main>
  );
}

export function ThankYou({ restaurant, onScanAgain }: { restaurant: string; onScanAgain: () => void }) {
  return (
    <Message title="Thank you!" action={<button type="button" className="qr-btn primary" onClick={onScanAgain}>Start a new order</button>}>
      <p>Thanks for dining at {restaurant}. Your order is complete.</p>
      <p>Scan again to start a new order.</p>
    </Message>
  );
}
