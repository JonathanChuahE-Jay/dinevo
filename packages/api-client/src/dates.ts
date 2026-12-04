/**
 * Business-day helpers. A "day" in Restaurant OS means a calendar day in the platform timezone
 * (Malaysia, UTC+8, no DST), NOT the browser's zone and NOT UTC. Using `toISOString().slice(0,10)`
 * is wrong for 8 hours of every day (00:00-08:00 Malaysian time is still "yesterday" in UTC).
 */
export const PLATFORM_TZ = "Asia/Kuala_Lumpur";

const fmt = new Intl.DateTimeFormat("en-CA", { timeZone: PLATFORM_TZ, year: "numeric", month: "2-digit", day: "2-digit" });

/** YYYY-MM-DD for the given instant in the platform timezone. */
export function businessDay(at: Date | number = new Date()): string {
  return fmt.format(at);
}

/** Today's business date. */
export const today = () => businessDay();

/** Business date `n` days before today (n may be negative). Malaysia has no DST, so 24h steps are exact. */
export function daysAgo(n: number, from: Date | number = new Date()): string {
  return businessDay(new Date(new Date(from).getTime() - n * 86_400_000));
}

/** Time of day label in the platform timezone, e.g. "23:30". */
export function clockTime(at: Date | number): string {
  return new Intl.DateTimeFormat("en-GB", { timeZone: PLATFORM_TZ, hour: "2-digit", minute: "2-digit", hour12: false }).format(at);
}
