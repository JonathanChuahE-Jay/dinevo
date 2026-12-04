import { parseMoney } from "@ros/api-client";

export const MIN_WAYS = 2;
export const MAX_WAYS = 20;

export const clampWays = (n: number) => Math.min(MAX_WAYS, Math.max(MIN_WAYS, Math.round(Number.isFinite(n) ? n : MIN_WAYS)));

/** Approximate equal shares (remainder sen go to the first shares). The server is authoritative. */
export function equalShares(balance: number, ways: number): number[] {
  const w = clampWays(ways);
  const base = Math.floor(Math.max(0, balance) / w);
  const extra = Math.max(0, balance) - base * w;
  return Array.from({ length: w }, (_, i) => base + (i < extra ? 1 : 0));
}

export function parseAmounts(inputs: string[]): (number | null)[] {
  return inputs.map((s) => (s.trim() === "" ? null : parseMoney(s)));
}

export const sumCents = (xs: (number | null)[]) => xs.reduce<number>((a, x) => a + (x ?? 0), 0);

/** balance - sum(entered). Positive = still to allocate; negative = over-allocated. */
export function remainingCents(balance: number, amounts: (number | null)[]): number {
  return balance - sumCents(amounts);
}

export function validateCustomSplit(balance: number, amounts: (number | null)[]): string | null {
  if (amounts.length < MIN_WAYS) return "Split between at least 2 people.";
  if (amounts.length > MAX_WAYS) return "Split between at most 20 people.";
  if (amounts.some((a) => a === null)) return "Enter an amount for every share.";
  if (amounts.some((a) => (a ?? 0) <= 0)) return "Every share must be more than zero.";
  const rem = remainingCents(balance, amounts);
  if (rem !== 0) return rem > 0 ? "Shares must add up to the full balance." : "Shares add up to more than the balance.";
  return null;
}

/** 1234 -> "12.34" (for editable amount inputs). */
export function centsToInput(c: number): string {
  const abs = Math.abs(Math.round(c));
  return `${c < 0 ? "-" : ""}${Math.floor(abs / 100)}.${String(abs % 100).padStart(2, "0")}`;
}
