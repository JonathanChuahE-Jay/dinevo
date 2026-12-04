import { useState, type FormEvent } from "react";
import type { CustomerProfile } from "@ros/api-client";
import { api } from "../lib/api";
import { useAction } from "../lib/hooks";
import { Sheet } from "../components/Sheet";
import { Field, Notice } from "../components/ui";

export function validateSignup(f: { name: string; identifier: string; password: string }): string | null {
  if (!f.name.trim()) return "Please enter your name.";
  const id = f.identifier.trim();
  if (!id) return "Enter an email address or phone number.";
  if (!id.includes("@") && id.replace(/[^\d]/g, "").length < 8) return "That does not look like a valid email or phone number.";
  if (f.password.length < 8) return "Password must be at least 8 characters.";
  return null;
}

export function AuthSheet({ onDone }: { onDone: (p: CustomerProfile | null) => void }) {
  const [mode, setMode] = useState<"login" | "signup">("login");
  const [name, setName] = useState("");
  const [identifier, setIdentifier] = useState("");
  const [password, setPassword] = useState("");
  const [local, setLocal] = useState<string | null>(null);
  const { busy, error, run } = useAction();

  async function submit(e: FormEvent) {
    e.preventDefault();
    setLocal(null);
    if (mode === "signup") {
      const v = validateSignup({ name, identifier, password });
      if (v) { setLocal(v); return; }
    } else if (!identifier.trim() || !password) { setLocal("Enter your email or phone and password."); return; }
    const id = identifier.trim();
    const p = await run(() => mode === "signup"
      ? api.customerSignup({ name: name.trim(), password, ...(id.includes("@") ? { email: id } : { phone: id }) })
      : api.customerLogin(id, password));
    if (p) onDone(p);
  }

  return (
    <Sheet title={mode === "login" ? "Log in" : "Create your account"} onClose={() => onDone(null)}>
      <form className="grid" onSubmit={submit} noValidate>
        {mode === "signup" && <Field label="Your name"><input data-autofocus value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" /></Field>}
        <Field label={mode === "signup" ? "Email or phone number" : "Email or phone"}>
          <input data-autofocus={mode === "login" || undefined} value={identifier} onChange={(e) => setIdentifier(e.target.value)} autoComplete="username" inputMode="email" />
        </Field>
        <Field label="Password" hint={mode === "signup" ? "At least 8 characters" : undefined}>
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete={mode === "signup" ? "new-password" : "current-password"} />
        </Field>
        {(local || error) && <Notice kind="error">{local || error}</Notice>}
        <button className="primary" disabled={busy}>{busy ? "Please wait…" : mode === "login" ? "Log in" : "Sign up"}</button>
        <button type="button" className="link" onClick={() => { setMode(mode === "login" ? "signup" : "login"); setLocal(null); }}>
          {mode === "login" ? "New here? Create an account" : "Already have an account? Log in"}
        </button>
      </form>
    </Sheet>
  );
}
