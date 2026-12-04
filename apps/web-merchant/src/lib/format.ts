/** Small pure parsing/formatting helpers shared by the forms. */

const pad = (n: number) => String(n).padStart(2, "0");

/** Local calendar date as YYYY-MM-DD (never UTC — a UTC date is "yesterday" for part of every Malaysian morning). */
export function ymd(d: Date = new Date()): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

export function addDays(day: string, n: number): string {
  const [y, m, d] = day.split("-").map(Number);
  return ymd(new Date(y, m - 1, d + n));
}

/** `datetime-local` / `date` input value → ISO string, or null when empty/invalid. */
export function toIso(local: string): string | null {
  if (!local) return null;
  const d = new Date(local);
  return Number.isNaN(d.getTime()) ? null : d.toISOString();
}

/** ISO string → `datetime-local` input value in the browser's timezone. */
export function toLocalInput(iso: string | null | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return `${ymd(d)}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function fmtDateTime(iso: string | null | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "—" : d.toLocaleString();
}

export function fmtTime(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "—" : `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function weekdayShort(day: string): string {
  const [y, m, d] = day.split("-").map(Number);
  return ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"][new Date(y, m - 1, d).getDay()] ?? "";
}

/** Whole number in [min,max]; null when blank, fractional or out of range. */
export function parseIntIn(s: string, min: number, max: number): number | null {
  const t = s.trim();
  if (!/^-?\d+$/.test(t)) return null;
  const n = parseInt(t, 10);
  return n >= min && n <= max ? n : null;
}

/** Finite decimal number; null when blank/invalid. */
export function parseNum(s: string): number | null {
  const t = s.trim();
  if (!/^-?\d+(\.\d+)?$/.test(t)) return null;
  const n = parseFloat(t);
  return Number.isFinite(n) ? n : null;
}

/** "10" or "7.5" (percent) → basis points; null if invalid or over 100%. */
export function percentToBps(s: string): number | null {
  const t = s.trim();
  if (!/^\d+(\.\d{1,2})?$/.test(t)) return null;
  const bps = Math.round(parseFloat(t) * 100);
  return bps > 0 && bps <= 10000 ? bps : null;
}

export const bpsToPercent = (bps: number) => String(bps / 100);

/** Comma/newline separated list → trimmed, de-duplicated (case-insensitive), non-empty items. */
export function splitList(s: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of s.split(/[,\n]/)) {
    const v = raw.trim();
    if (v && !seen.has(v.toLowerCase())) { seen.add(v.toLowerCase()); out.push(v); }
  }
  return out;
}

export const isHttpUrl = (s: string) => { try { const u = new URL(s); return u.protocol === "https:" || u.protocol === "http:"; } catch { return false; } };
export const isHttpsUrl = (s: string) => { try { return new URL(s).protocol === "https:"; } catch { return false; } };
export const isHexColour = (s: string) => /^#[0-9a-fA-F]{6}$/.test(s);
export const isEmail = (s: string) => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(s);
export const isHm = (s: string) => /^([01]\d|2[0-3]):[0-5]\d$/.test(s);
export const hmToMinutes = (s: string) => parseInt(s.slice(0, 2), 10) * 60 + parseInt(s.slice(3, 5), 10);

/** Gift cards only ever expose the last 4 characters of the code. */
export const maskCode = (last4: string) => `•••• •••• •••• ${last4}`;

export const titleCase = (s: string) => s.replace(/_/g, " ").replace(/^\w/, (c) => c.toUpperCase());
