export interface SettlementRow {
  id: string; merchant_id?: string; period_start: string; period_end: string;
  gross_online_cents: number; refunds_cents: number; other_online_cents: number; reward_net_cents: number;
  commission_cents: number; subscription_cents: number; net_payout_cents: number; status: string; payout_ref?: string;
}
export interface SettlementTotals {
  gross: number; refunds: number; other: number; reward: number; commission: number; subscription: number; net: number; count: number;
}

export function settlementTotals(rows: SettlementRow[]): SettlementTotals {
  const t: SettlementTotals = { gross: 0, refunds: 0, other: 0, reward: 0, commission: 0, subscription: 0, net: 0, count: rows.length };
  for (const r of rows) {
    t.gross += r.gross_online_cents ?? 0; t.refunds += r.refunds_cents ?? 0; t.other += r.other_online_cents ?? 0;
    t.reward += r.reward_net_cents ?? 0; t.commission += r.commission_cents ?? 0; t.subscription += r.subscription_cents ?? 0; t.net += r.net_payout_cents ?? 0;
  }
  return t;
}

/** Cross-merchant reward netting is zero-sum, so a non-zero total across all listed settlements signals a problem. */
export function rewardSumIsBalanced(rows: SettlementRow[]): boolean {
  return settlementTotals(rows).reward === 0;
}

const DATE_RE = /^(\d{4})-(\d{2})-(\d{2})$/;
export function parseIsoDate(s: string): Date | null {
  const m = DATE_RE.exec(s);
  if (!m) return null;
  const d = new Date(Date.UTC(+m[1], +m[2] - 1, +m[3]));
  return d.getUTCFullYear() === +m[1] && d.getUTCMonth() === +m[2] - 1 && d.getUTCDate() === +m[3] ? d : null;
}

export const MAX_SETTLEMENT_DAYS = 93;

/** Mirrors the server rule: valid dates, to >= from, span of at most 93 days. */
export function validateSettlementRange(from: string, to: string): string | null {
  const f = parseIsoDate(from), t = parseIsoDate(to);
  if (!f || !t) return "Choose both a start and an end date.";
  if (t < f) return "The end date must not be before the start date.";
  if ((t.getTime() - f.getTime()) / 86400000 > MAX_SETTLEMENT_DAYS) return `The period can span at most ${MAX_SETTLEMENT_DAYS} days.`;
  return null;
}

export function validateBillingMonth(month: string): string | null {
  return /^\d{4}-(0[1-9]|1[0-2])$/.test(month) ? null : "Choose a billing month (YYYY-MM).";
}

/** Convert a percent string such as "8" or "6.5" to basis points; null when invalid or outside 0..max. */
export function percentToBps(input: string, maxBps: number): number | null {
  const s = input.trim();
  if (!/^\d+(\.\d{1,2})?$/.test(s)) return null;
  const bps = Math.round(parseFloat(s) * 100);
  return bps >= 0 && bps <= maxBps ? bps : null;
}

export function validatePayoutRef(ref: string): string | null {
  return ref.trim() ? null : "A bank transfer reference is required.";
}
