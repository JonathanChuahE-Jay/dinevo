const prefix = "ros.qr.";
const callPrefix = "ros.qr.call.";

function store(): Storage | null {
  try { return typeof sessionStorage === "undefined" ? null : sessionStorage; } catch { return null; }
}

export const secretKey = (token: string) => prefix + token;

export function loadSecret(token: string): string | null {
  try { return store()?.getItem(secretKey(token)) ?? null; } catch { return null; }
}
export function saveSecret(token: string, secret: string) {
  try { store()?.setItem(secretKey(token), secret); } catch { /* private mode: rejoin just won't work */ }
}
export function clearSecret(token: string) {
  try { store()?.removeItem(secretKey(token)); } catch { /* ignore */ }
}

export const CALL_COOLDOWN_MS = 60_000;

export function loadLastCall(token: string): number {
  try { return Number(store()?.getItem(callPrefix + token) ?? 0) || 0; } catch { return 0; }
}
export function saveLastCall(token: string, ts: number) {
  try { store()?.setItem(callPrefix + token, String(ts)); } catch { /* ignore */ }
}

/** Milliseconds left before "Call staff" can be used again (0 = ready). */
export function cooldownRemaining(lastCallTs: number, now: number, cooldownMs = CALL_COOLDOWN_MS): number {
  if (!lastCallTs) return 0;
  return Math.max(0, Math.min(cooldownMs, lastCallTs + cooldownMs - now));
}

/** Extract the QR token from `/t/<token>`; null when the path is not a table URL. */
export function parseTokenFromPath(pathname: string): string | null {
  const m = /^\/t\/([^/]+)\/?$/.exec(pathname);
  if (!m) return null;
  try { return decodeURIComponent(m[1]); } catch { return null; }
}
