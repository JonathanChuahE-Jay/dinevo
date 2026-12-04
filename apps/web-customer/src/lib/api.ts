import { ApiError, CustomerApi, localStorageTokens } from "@ros/api-client";
import { buildQuery } from "./format";

export const api = new CustomerApi("", localStorageTokens("ros.customer.tokens"));

/** GET with a query string built from a params object (empty values omitted). */
export function getQ<T = any>(path: string, params: Record<string, string | number | boolean | null | undefined> = {}) {
  return api.get<T>(path + buildQuery(params));
}

/**
 * Public endpoints optionally use the session. If a stale token makes one return 401 the client has
 * already dropped it, so a single retry goes through anonymously.
 */
export async function retryAnon<T>(fn: () => Promise<T>): Promise<T> {
  try { return await fn(); } catch (e) {
    if (e instanceof ApiError && e.status === 401) return fn();
    throw e;
  }
}

export const PAYMENT_METHODS = [
  { code: "card", label: "Card" },
  { code: "duitnow_qr", label: "DuitNow QR" },
  { code: "ewallet", label: "E-wallet" },
  { code: "fpx", label: "FPX online banking" },
] as const;
export type PaymentMethod = (typeof PAYMENT_METHODS)[number]["code"];

export const PUSH_TOKEN_KEY = "ros.pushToken";
