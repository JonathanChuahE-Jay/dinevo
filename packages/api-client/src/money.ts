/** Money is always integer sen (minor units). */
export function formatMoney(cents: number, currency = "MYR"): string {
  const sign = cents < 0 ? "-" : "";
  const abs = Math.abs(Math.round(cents));
  const s = `${Math.floor(abs / 100)}.${String(abs % 100).padStart(2, "0")}`;
  return `${sign}${currency === "MYR" ? "RM" : currency + " "}${s.replace(/\B(?=(\d{3})+(?!\d))/g, ",")}`;
}

/** Parse a user-entered amount like "12.5" or "RM 12.50" into sen; null if invalid. */
export function parseMoney(input: string): number | null {
  const t = input.replace(/[^0-9.]/g, "");
  if (!/^\d+(\.\d{0,2})?$/.test(t)) return null;
  const [a, b = ""] = t.split(".");
  return parseInt(a, 10) * 100 + parseInt((b + "00").slice(0, 2), 10);
}

export function newId(): string {
  return crypto.randomUUID();
}
