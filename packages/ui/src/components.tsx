import { useEffect, useRef, useState, type ReactNode } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Icon } from "./icons";
import { ApiError, type Api } from "@ros/api-client";
import { useSession } from "./session";

export function errMsg(e: unknown): string {
  if (e instanceof ApiError) return e.isNetwork ? "Cannot reach the server" : e.message;
  return e instanceof Error ? e.message : String(e);
}

export function Banner({ kind = "info", children }: { kind?: "info" | "warn" | "error" | "ok"; children: ReactNode }) {
  return <div className={`banner ${kind}`} role={kind === "error" ? "alert" : "status"}>{children}</div>;
}

export function Modal({ title, onClose, children, wide, closeDisabled = false }: { title: string; onClose: () => void; children: ReactNode; wide?: boolean; closeDisabled?: boolean }) {
  const [open, setOpen] = useState(true);
  const trigger = useRef(document.activeElement as HTMLElement | null);
  const closeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(closeTimer.current), []);
  const close = () => {
    if (!open || closeDisabled) return;
    setOpen(false);
    closeTimer.current = setTimeout(onClose, window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ? 120 : 200);
  };
  return (
    <Dialog.Root open={open} onOpenChange={(next) => { if (!next) close(); }}>
      <Dialog.Portal container={trigger.current?.closest("dialog") ?? document.body}>
        <Dialog.Overlay className="modal-back shared-modal-back" />
        <Dialog.Content className={`modal shared-modal ${wide ? "wide" : ""}`} aria-describedby={undefined} aria-modal="true"
          onPointerDownOutside={(e) => e.preventDefault()}
          onCloseAutoFocus={(e) => { e.preventDefault(); trigger.current?.focus(); }}>
          <div className="modal-head"><Dialog.Title asChild><h3>{title}</h3></Dialog.Title><button type="button" className="ghost" disabled={closeDisabled} onClick={close} aria-label="Close"><Icon name="close" /></button></div>
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/** Runs an async action with a busy flag and error capture. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function run<T>(fn: () => Promise<T>): Promise<T | undefined> {
    if (busy) return;
    setBusy(true); setError(null);
    try { return await fn(); } catch (e) { setError(errMsg(e)); } finally { setBusy(false); }
  }
  return { busy, error, run, setError };
}

type LoginMode = "password" | "pin" | "signup";

/** Email/password login (+ optional PIN login and merchant signup). */
export function LoginScreen({ api, title, pin, signup, onDone }: { api: Api; title: string; pin?: boolean; signup?: boolean; onDone: () => void }) {
  const [mode, setMode] = useState<LoginMode>(pin ? "pin" : "password");
  const { busy, error, run } = useAction();
  const [f, setF] = useState({ email: "", password: "", merchant: localStorage.getItem("ros.merchant") ?? "", code: "", pin: "", merchantName: "", ownerName: "" });
  const [notice, setNotice] = useState("");
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value });

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    await run(async () => {
      if (mode === "pin") {
        localStorage.setItem("ros.merchant", f.merchant);
        await api.pinLogin(f.merchant.trim(), f.code.trim(), f.pin);
        onDone();
      } else if (mode === "signup") {
        const r = await api.signup({ merchant_name: f.merchantName, owner_name: f.ownerName, email: f.email, password: f.password });
        setNotice(r.status === "active" ? "Account created. You can log in now." : "Account created. A platform admin must approve your restaurant before you can log in.");
        setMode("password");
      } else {
        const r = await api.login(f.email, f.password);
        const ms = r.memberships ?? [];
        if (ms.length > 1 && !r.active) await api.switchContext(ms[0].id);
        onDone();
      }
    });
  }
  return (
    <div className="center">
      <form className="card login" onSubmit={submit}>
        <div className="login-brand"><Icon name="utensils" size={28} /><span>Dinevo<span className="login-eyebrow">RESTAURANT OS</span></span></div>
        <h2>{title}</h2>
        {notice && <Banner kind="ok">{notice}</Banner>}
        {error && <Banner kind="error">{error}</Banner>}
        {mode === "signup" && (<>
          <label>Restaurant name<input required value={f.merchantName} onChange={set("merchantName")} /></label>
          <label>Your name<input required value={f.ownerName} onChange={set("ownerName")} /></label>
        </>)}
        {mode === "pin" ? (<>
          <label>Restaurant code<input required value={f.merchant} onChange={set("merchant")} autoCapitalize="off" /></label>
          <label>Staff code<input required value={f.code} onChange={set("code")} autoCapitalize="characters" /></label>
          <label>PIN<input required type="password" inputMode="numeric" value={f.pin} onChange={set("pin")} /></label>
        </>) : (<>
          <label>Email<input required type="email" value={f.email} onChange={set("email")} autoComplete="username" /></label>
          <label>Password<input required type="password" minLength={mode === "signup" ? 8 : undefined} value={f.password} onChange={set("password")} autoComplete={mode === "signup" ? "new-password" : "current-password"} /></label>
        </>)}
        <button className="primary" disabled={busy}>{busy ? "…" : mode === "signup" ? "Create account" : "Log in"}</button>
        <div className="row gap small">
          {pin && mode !== "pin" && <button type="button" className="link" onClick={() => setMode("pin")}>Staff PIN login</button>}
          {pin && mode === "pin" && <button type="button" className="link" onClick={() => setMode("password")}>Email login</button>}
          {signup && mode !== "signup" && <button type="button" className="link" onClick={() => setMode("signup")}>Register a restaurant</button>}
          {signup && mode === "signup" && <button type="button" className="link" onClick={() => setMode("password")}>Back to login</button>}
        </div>
      </form>
    </div>
  );
}

/** Header with merchant/role switch, branch picker and logout. */
export function TopBar({ title, children }: { title: string; children?: ReactNode }) {
  const { me, api, logout, branchId, setBranchId, refreshMe } = useSession();
  const [branches, setBranches] = useState<{ id: string; name: string }[]>([]);
  const [confirmLogout, setConfirmLogout] = useState(false);
  const [logoutError, setLogoutError] = useState<string | null>(null);
  const [loggingOut, setLoggingOut] = useState(false);
  useEffect(() => {
    let active = true;
    if (me?.merchant_id) void api.branches().then((b) => {
      if (!active) return;
      setBranches(b ?? []);
      if (!branchId && b?.[0]) setBranchId(b[0].id);
    }).catch(() => {});
    return () => { active = false; };
  }, [api, me?.merchant_id, branchId, setBranchId]);
  return (
    <header className="topbar">
      <Icon name="utensils" /><strong>{title}</strong><span className="muted small">v0.2.0</span>
      {branches.length > 1 && !me?.branch_id && (
        <select value={branchId ?? ""} onChange={(e) => setBranchId(e.target.value)} aria-label="Branch">
          {branches.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
        </select>
      )}
      {branches.length === 1 && <span className="muted">{branches[0].name}</span>}
      <span className="spacer" />
      {children}
      {me && (me.memberships ?? []).length > 1 && (
        <select value={me.active_membership_id ?? ""} aria-label="Switch role"
          onChange={async (e) => { await api.switchContext(e.target.value); await refreshMe(); location.reload(); }}>
          {(me.memberships ?? []).map((m) => <option key={m.id} value={m.id}>{m.merchant_name} · {m.role}</option>)}
        </select>
      )}
      <span className="muted small">{me?.user.name} ({me?.role})</span>
      <button className="ghost" onClick={() => { setLogoutError(null); setConfirmLogout(true); }}><Icon name="log-out" size={16} /> Log out</button>
      {confirmLogout && <Modal title="Log out of Dinevo?" closeDisabled={loggingOut} onClose={() => setConfirmLogout(false)}>
        <p>You can sign back in to continue your work.</p>
        {logoutError && <Banner kind="error">{logoutError}</Banner>}
        <div className="row gap"><button type="button" disabled={loggingOut} onClick={() => setConfirmLogout(false)}>Stay signed in</button><button type="button" className="primary" disabled={loggingOut} onClick={async () => {
          setLoggingOut(true);
          try { await logout(); } catch (e) { setLogoutError(errMsg(e)); } finally { setLoggingOut(false); }
        }}>{loggingOut ? "Logging out…" : "Confirm log out"}</button></div>
      </Modal>}
    </header>
  );
}
