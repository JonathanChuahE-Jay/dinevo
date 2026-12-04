import { formatMoney, parseMoney } from "@ros/api-client";

export function buildQuery(params: Record<string, string | number | boolean | null | undefined>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === "" || v === false) continue;
    p.set(k, String(v));
  }
  const s = p.toString();
  return s ? "?" + s : "";
}

const pad = (n: number) => String(n).padStart(2, "0");

/** Local calendar date (NOT UTC) as YYYY-MM-DD, so "today" is right around midnight. */
export function localDateISO(d: Date = new Date()): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

export function addDays(d: Date, n: number): Date {
  const x = new Date(d.getFullYear(), d.getMonth(), d.getDate() + n, 12);
  return x;
}

export function formatDateTime(iso: string | number | Date | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "—";
  return d.toLocaleString(undefined, { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });
}
export function formatDate(iso: string | number | Date | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  return isNaN(d.getTime()) ? "—" : d.toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });
}
export function formatTime(iso: string | number | Date): string {
  const d = new Date(iso);
  return isNaN(d.getTime()) ? "—" : d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
}

export interface StampProgress { count: number; target: number; pct: number; remaining: number; complete: boolean }
export function stampProgress(stamps: number, target: number): StampProgress {
  const t = Math.max(0, Math.floor(target || 0));
  const c = Math.max(0, Math.floor(stamps || 0));
  if (t === 0) return { count: c, target: 0, pct: 0, remaining: 0, complete: false };
  const count = Math.min(c, t);
  return { count, target: t, pct: Math.round((count / t) * 100), remaining: t - count, complete: count >= t };
}

/** Points are worth `pointValueCents` each; the server floors the total. */
export function pointsValueCents(points: number, pointValueCents: number): number {
  return Math.max(0, Math.floor((points || 0) * (pointValueCents || 0)));
}

export const DEPOSIT_REFUND_WINDOW_MS = 24 * 3600 * 1000;
/** Deposit is refunded only when cancelling at least 24 hours before the booking. */
export function depositRefundable(startsAt: string | number | Date, now: number = Date.now()): boolean {
  return new Date(startsAt).getTime() - now >= DEPOSIT_REFUND_WINDOW_MS;
}
export const depositTotal = (perHeadCents: number, party: number) => Math.max(0, Math.round((perHeadCents || 0) * Math.max(0, party || 0)));

export function secondsLeft(expiresAtMs: number, now: number = Date.now()): number {
  return Math.max(0, Math.ceil((expiresAtMs - now) / 1000));
}
export function formatCountdown(secs: number): string {
  const s = Math.max(0, Math.floor(secs));
  return `${Math.floor(s / 60)}:${pad(s % 60)}`;
}

export function distanceLabel(km: number | null | undefined): string {
  if (km === null || km === undefined) return "";
  return km < 1 ? `${Math.round(km * 1000)} m` : `${km.toFixed(1)} km`;
}
export const priceLabel = (level: number) => (level > 0 ? "$".repeat(Math.min(4, level)) : "");

export function voucherLabel(kind: string, value: number): string {
  return kind === "percent" ? `${value / 100}% off` : `${formatMoney(value)} off`;
}

export const GIFT_MIN_CENTS = 1000;
export const GIFT_MAX_CENTS = 200000;
export const giftAmountValid = (c: number | null) => c !== null && Number.isInteger(c) && c >= GIFT_MIN_CENTS && c <= GIFT_MAX_CENTS;

export const isUuid = (s: string) => /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(s.trim());

const DAYS = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];
const DAY_LABEL: Record<string, string> = { mon: "Mon", tue: "Tue", wed: "Wed", thu: "Thu", fri: "Fri", sat: "Sat", sun: "Sun" };

function slotText(v: unknown): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "string") return v;
  if (Array.isArray(v)) return v.map(slotText).filter(Boolean).join(", ");
  if (typeof v === "object") {
    const o = v as Record<string, unknown>;
    if (o.closed === true) return "Closed";
    const open = o.open ?? o.from ?? o.start, close = o.close ?? o.to ?? o.end;
    if (open && close) return `${open}–${close}`;
  }
  return "";
}

/** Tolerant reader for the free-form opening_hours JSON: { mon: "09:00-22:00", tue: [{open,close}] ... }. */
export function openingHoursRows(raw: unknown): { day: string; text: string }[] {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return [];
  const o = raw as Record<string, unknown>;
  const rows: { day: string; text: string }[] = [];
  for (const d of DAYS) {
    const key = Object.keys(o).find((k) => k.toLowerCase().slice(0, 3) === d);
    if (key === undefined) continue;
    rows.push({ day: DAY_LABEL[d], text: slotText(o[key]) || "Closed" });
  }
  return rows;
}

/** User-typed RM amount -> sen; null when invalid, 0 for blank. */
export function parseMoneyInput(input: string): number | null {
  if (!input.trim()) return 0;
  return parseMoney(input);
}
