import { useState, type ReactNode } from "react";
import { Banner, Modal } from "@ros/ui";

export const short = (id?: string | null) => (id ? id.slice(0, 8) : "—");

/** Trigger a browser download of text content. */
export function downloadText(filename: string, text: string, mime = "text/csv;charset=utf-8") {
  const url = URL.createObjectURL(new Blob([text], { type: mime }));
  const a = document.createElement("a");
  a.href = url; a.download = filename; document.body.appendChild(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** Loading / error / empty wrapper for lists. */
export function DataState({ loading, error, empty, emptyText = "Nothing to show.", onRetry, children }: {
  loading: boolean; error: string | null; empty?: boolean; emptyText?: string; onRetry?: () => void; children: ReactNode;
}) {
  if (error) return <Banner kind="error"><div className="row gap wrap"><span>Could not load: {error}</span>{onRetry && <button onClick={onRetry}>Retry</button>}</div></Banner>;
  if (loading) return <p className="muted" role="status">Loading…</p>;
  if (empty) return <p className="muted">{emptyText}</p>;
  return <>{children}</>;
}

/** Confirmation dialog, optionally collecting a required free-text reason. */
export function ConfirmDialog({ title, message, confirmLabel = "Confirm", danger, reasonLabel, busy, disabled, error, onConfirm, onCancel }: {
  title: string; message: ReactNode; confirmLabel?: string; danger?: boolean; reasonLabel?: string;
  busy: boolean; disabled?: boolean; error?: string | null; onConfirm: (reason: string) => void; onCancel: () => void;
}) {
  const [reason, setReason] = useState("");
  const needsReason = !!reasonLabel;
  const blocked = busy || !!disabled || (needsReason && !reason.trim());
  return (
    <Modal title={title} onClose={() => { if (!busy) onCancel(); }}>
      <div>{message}</div>
      {needsReason && <label>{reasonLabel}<textarea rows={3} value={reason} onChange={(e) => setReason(e.target.value)} autoFocus /></label>}
      {error && <Banner kind="error">{error}</Banner>}
      <div className="row gap">
        <span className="spacer" />
        <button onClick={onCancel} disabled={busy}>Cancel</button>
        <button className={danger ? "danger" : "primary"} disabled={blocked} onClick={() => onConfirm(reason.trim())}>{busy ? "Working…" : confirmLabel}</button>
      </div>
    </Modal>
  );
}

/** Slide-in side panel. */
export function Drawer({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  return (
    <div className="drawer-back" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <aside className="drawer" role="dialog" aria-label={title}>
        <div className="modal-head"><h3>{title}</h3><button className="ghost" onClick={onClose} aria-label="Close">✕</button></div>
        {children}
      </aside>
    </div>
  );
}

export function StatusTag({ status }: { status: string }) {
  const ok = ["active", "approved", "paid", "ok", "resolved", "published", "matched"];
  const warn = ["pending", "open", "in_progress", "requested", "unpaid", "draft", "hidden"];
  return <span className={`tag ${ok.includes(status) ? "ok" : warn.includes(status) ? "warn" : "err"}`}>{status}</span>;
}
