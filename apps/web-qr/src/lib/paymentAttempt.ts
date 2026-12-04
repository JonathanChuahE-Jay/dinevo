import { newId } from "@ros/api-client";

/**
 * Keeps ONE idempotency id per payment attempt. The id is reused while an attempt
 * is unresolved (e.g. network error -> retry) and discarded once the server gave a
 * definitive answer (captured or failed), so a declined card retries with a NEW id.
 */
export class PaymentAttempt {
  private key = "";
  private id = "";

  static keyOf(splitId: string | undefined, method: string, amount: number | undefined) {
    return `${splitId ?? "full"}|${method}|${amount ?? "all"}`;
  }

  idFor(key: string): string {
    if (this.key !== key || !this.id) { this.key = key; this.id = newId(); }
    return this.id;
  }

  reset() { this.key = ""; this.id = ""; }
}
