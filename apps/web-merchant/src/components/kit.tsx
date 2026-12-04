import { useState, type ReactNode } from "react";
import { Icon, Banner, useAction, useLoad } from "@ros/ui";
import { moduleMissing, notIncludedMessage, explain } from "../lib/errors";
import type { Result } from "../lib/result";

/** Loads data and renders loading / error / "not in your plan" states; children get the data. */
export function Load<T>({ q, children, empty }: { q: ReturnType<typeof useLoad<T>>; children: (d: T) => ReactNode; empty?: ReactNode }) {
  if (q.loading && q.data == null) return <p className="muted">Loading…</p>;
  if (q.error && q.data == null) return <PlanOrError message={q.error} />;
  if (q.data == null) return null;
  const d = q.data as any;
  if (empty && Array.isArray(d) && d.length === 0) return <>{empty}</>;
  return <>{children(q.data)}</>;
}

/** The loader stores only a message, so recognise the plan message we generate and render it as a calm notice. */
export function PlanOrError({ message }: { message: string }) {
  const plan = message.startsWith("Not included in your plan");
  return <Banner kind={plan ? "info" : "error"}>{message}</Banner>;
}

/** useLoad whose errors are already translated (402 module → friendly text). */
export function useApi<T>(fn: () => Promise<T>, deps: unknown[] = [], map: Record<string, string> = {}) {
  return useLoad<T>(async () => { try { return await fn(); } catch (e) { throw explain(e, map); } }, deps);
}

export function Card({ title, actions, children }: { title?: string; actions?: ReactNode; children: ReactNode }) {
  return <section className="card grid">{(title || actions) && <div className="row gap wrap"><h3 style={{ margin: 0 }}>{title}</h3><span className="spacer" />{actions}</div>}{children}</section>;
}

export function Tag({ kind = "", children }: { kind?: "ok" | "warn" | "err" | ""; children: ReactNode }) {
  return <span className={`tag ${kind}`}>{children}</span>;
}

export function Page({ title, intro, children }: { title: string; intro?: string; children: ReactNode }) {
  return <><div><h2 style={{ margin: 0 }}>{title}</h2>{intro && <p className="muted" style={{ margin: ".25rem 0 0" }}>{intro}</p>}</div>{children}</>;
}

/** Runs a validated payload action: shows validation text, server errors and a success note. */
export function useSubmit(map: Record<string, string> = {}) {
  const act = useAction();
  const [done, setDone] = useState("");
  async function submit<T, R>(payload: Result<T>, send: (v: T) => Promise<R>, ok = "Saved.", after?: (r: R) => void) {
    setDone("");
    if (!payload.ok) { act.setError(payload.error); return undefined; }
    const r = await act.run(async () => { try { return await send(payload.value); } catch (e) { throw explain(e, map); } });
    if (r !== undefined) { setDone(ok); after?.(r); }
    return r;
  }
  return { ...act, done, submit, setDone };
}

export function Status({ error, done }: { error?: string | null; done?: string }) {
  return <>{error && <Banner kind={error.startsWith("Not included") ? "info" : "error"}>{error}</Banner>}{done && <Banner kind="ok">{done}</Banner>}</>;
}

export function CopyBtn({ text, label = "Copy" }: { text: string; label?: string }) {
  const [ok, setOk] = useState(false);
  const [error, setError] = useState("");
  return <><button type="button" className="small" onClick={async () => { setError(""); try { await navigator.clipboard.writeText(text); setOk(true); setTimeout(() => setOk(false), 1500); } catch { setError("Could not copy. Select the text and copy it manually."); } }}>{ok ? <><Icon name="check" size={16} /> Copied</> : label}</button>{error && <span role="status" className="err small">{error}</span>}</>;
}

/** Shown once: secrets (API keys, webhook secrets) are never retrievable again. */
export function Secret({ value, note, onClose }: { value: string; note: string; onClose: () => void }) {
  return (
    <Banner kind="warn">
      <div><b>{note}</b></div>
      <div className="row gap wrap" style={{ marginTop: ".4rem" }}><code style={{ wordBreak: "break-all" }}>{value}</code><CopyBtn text={value} /><button type="button" className="small" onClick={onClose}>I've saved it</button></div>
    </Banner>
  );
}

export function download(name: string, text: string, type = "text/csv") {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement("a"); a.href = url; a.download = name; a.click(); URL.revokeObjectURL(url);
}

export { moduleMissing, notIncludedMessage };
