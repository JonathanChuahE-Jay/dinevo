import { Icon } from "@ros/ui";
import { useEffect, useState } from "react";
import { CALL_COOLDOWN_MS, cooldownRemaining, loadLastCall, saveLastCall } from "../lib/storage";
import { callStaff } from "../lib/guestApi";
import { useAction } from "../lib/useAction";

export function Header({ restaurant, branch, table, token, secret, onNotice }: {
  restaurant: string; branch: string; table: string; token: string; secret: string;
  onNotice: (kind: "ok" | "error" | "info", text: string) => void;
}) {
  const [last, setLast] = useState(() => loadLastCall(token));
  const [now, setNow] = useState(() => Date.now());
  const { busy, run } = useAction();
  const left = cooldownRemaining(last, now, CALL_COOLDOWN_MS);

  useEffect(() => {
    if (left <= 0) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [left > 0]); // eslint-disable-line react-hooks/exhaustive-deps

  async function call() {
    let failure = "";
    const r = await run(async () => {
      try { return await callStaff(secret); } catch (e) { failure = e instanceof Error ? e.message : "Could not call staff"; throw e; }
    });
    if (!r) { onNotice("error", failure ? `Could not call staff: ${failure}` : "Could not call staff. Please try again or wave to a team member."); return; }
    const t = Date.now();
    setLast(t); setNow(t); saveLastCall(token, t);
    onNotice("ok", r.throttled ? "Staff have already been notified. Someone will be with you shortly." : "Staff have been notified and will be with you shortly.");
  }

  return (
    <header className="qr-header">
      <div className="qr-header-title">
        <h1>{restaurant}</h1>
        <p className="qr-sub">{[branch, table].filter(Boolean).join(" · ")}</p>
      </div>
      <button type="button" className="qr-btn qr-call" onClick={call} disabled={busy || left > 0} aria-label={left > 0 ? `Staff called. You can call again in ${Math.ceil(left / 1000)} seconds` : "Call staff"}>
        <Icon name="bell" size={18} />{busy ? "Calling…" : left > 0 ? `Called (${Math.ceil(left / 1000)}s)` : "Call staff"}
      </button>
    </header>
  );
}
