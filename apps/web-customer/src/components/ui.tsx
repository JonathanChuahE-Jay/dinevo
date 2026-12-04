import { Icon } from "@ros/ui";
import { useState, type ReactNode } from "react";
import { FALLBACK_DISCLAIMER } from "../lib/allergens";
import { useToast } from "./Toast";

export function Notice({ kind = "info", children }: { kind?: "info" | "warn" | "error" | "ok"; children: ReactNode }) {
  return <div className={`banner ${kind}`} role={kind === "error" ? "alert" : "status"}>{children}</div>;
}

export function Loading({ label = "Loading…" }: { label?: string }) {
  return <div className="state" role="status" aria-live="polite"><span className="spinner" aria-hidden="true" /> {label}</div>;
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return <div className="state empty"><strong>{title}</strong>{children && <div className="muted small">{children}</div>}</div>;
}

export function ErrorState({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div className="banner error" role="alert">
      <div>{message}</div>
      {onRetry && <button className="small-btn" onClick={onRetry}>Try again</button>}
    </div>
  );
}

/** Standard rendering of a query's loading / error state. Returns null when data should render. */
export function QueryState({ loading, error, onRetry, label }: { loading: boolean; error: string | null; onRetry?: () => void; label?: string }) {
  if (loading) return <Loading label={label} />;
  if (error) return <ErrorState message={error} onRetry={onRetry} />;
  return null;
}

export function Disclaimer({ text }: { text?: string | null }) {
  return <p className="disclaimer" role="note"><Icon name="info" size={15} /> {text || FALLBACK_DISCLAIMER}</p>;
}

export function Stars({ value, size = "" }: { value: number; size?: string }) {
  const v = Math.max(0, Math.min(5, value));
  return (
    <span className={`stars ${size}`} role="img" aria-label={`${v.toFixed(1)} out of 5 stars`}>
      {[1, 2, 3, 4, 5].map((i) => <span key={i} className={v >= i - 0.25 ? "on" : v >= i - 0.75 ? "half" : ""} aria-hidden="true"><Icon name="star" size={16} /></span>)}
    </span>
  );
}

export function StarInput({ value, onChange, label = "Rating" }: { value: number; onChange: (n: number) => void; label?: string }) {
  return (
    <div role="radiogroup" aria-label={label} className="star-input">
      {[1, 2, 3, 4, 5].map((i) => (
        <button key={i} type="button" role="radio" aria-checked={value === i} aria-label={`${i} star${i > 1 ? "s" : ""}`}
          className={`ghost star ${value >= i ? "on" : ""}`} onClick={() => onChange(i)}><Icon name="star" size={24} /></button>
      ))}
    </div>
  );
}

export function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const toast = useToast();
  const [done, setDone] = useState(false);
  async function copy() {
    try {
      if (navigator.clipboard) await navigator.clipboard.writeText(text);
      else throw new Error("no clipboard");
      setDone(true); setTimeout(() => setDone(false), 1800);
      toast.show("Copied");
    } catch { toast.error("Could not copy — select the text and copy it manually"); }
  }
  return <button type="button" onClick={copy}>{done ? <><Icon name="check" size={16} /> Copied</> : label}</button>;
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return <label className="field"><span>{label}</span>{children}{hint && <span className="hint">{hint}</span>}</label>;
}

export function Chips({ items, onToggle, selected, label }: { items: readonly { code: string; label: string }[]; selected: string[]; onToggle: (code: string) => void; label: string }) {
  return (
    <div className="chips" role="group" aria-label={label}>
      {items.map((it) => {
        const on = selected.includes(it.code);
        return <button key={it.code} type="button" className={`chip ${on ? "on" : ""}`} aria-pressed={on} onClick={() => onToggle(it.code)}>{on && <Icon name="check" size={14} />}{it.label}</button>;
      })}
    </div>
  );
}

export function Section({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="section">
      <div className="row"><h2>{title}</h2><span className="spacer" />{action}</div>
      {children}
    </section>
  );
}

export function LoginPrompt({ onLogin, what }: { onLogin: () => void; what: string }) {
  return (
    <div className="state empty">
      <strong>Sign in to see {what}</strong>
      <button className="primary" onClick={onLogin}>Log in or sign up</button>
    </div>
  );
}

export function BackBar({ title, onBack, children }: { title: string; onBack: () => void; children?: ReactNode }) {
  return (
    <div className="backbar">
      <button className="ghost" onClick={onBack} aria-label="Back"><Icon name="arrow-left" size={20} /></button>
      <h1>{title}</h1>
      <span className="spacer" />
      {children}
    </div>
  );
}
