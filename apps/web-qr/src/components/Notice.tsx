export interface NoticeState { kind: "ok" | "error" | "info"; text: string }

/** Transient message area; always mounted so screen readers announce changes. */
export function Notice({ notice, onDismiss }: { notice: NoticeState | null; onDismiss: () => void }) {
  return (
    <div className="qr-notice" aria-live="polite" aria-atomic="true">
      {notice ? (
        <p className={`qr-banner ${notice.kind}`} role={notice.kind === "error" ? "alert" : undefined}>
          <span>{notice.text}</span>
          <button type="button" className="qr-link" onClick={onDismiss} aria-label="Dismiss message">Dismiss</button>
        </p>
      ) : null}
    </div>
  );
}
