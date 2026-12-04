/** Parse the commission override input (percent, e.g. "7.5") into bps 0..3000. Empty = no override (null). */
export type CommissionInput = { ok: true; bps: number | null } | { ok: false; error: string };

export function parseCommissionOverride(input: string): CommissionInput {
  const s = input.trim();
  if (s === "") return { ok: true, bps: null };
  if (!/^\d+(\.\d{1,2})?$/.test(s)) return { ok: false, error: "Enter a percentage like 7 or 7.5 (up to 2 decimals)." };
  const bps = Math.round(parseFloat(s) * 100);
  if (bps > 3000) return { ok: false, error: "Commission cannot exceed 30% (3000 bps)." };
  return { ok: true, bps };
}

export function formatBps(bps: number | null | undefined): string {
  return bps === null || bps === undefined ? "—" : `${(bps / 100).toFixed(2).replace(/\.?0+$/, "")}%`;
}
