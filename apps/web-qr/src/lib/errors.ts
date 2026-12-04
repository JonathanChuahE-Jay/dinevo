import { ApiError } from "@ros/api-client";

export function isNetworkError(e: unknown): boolean {
  return e instanceof ApiError && e.isNetwork;
}

/** Human readable message for any thrown value. */
export function errMsg(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.isNetwork) return "You appear to be offline. Check your connection and try again.";
    return e.message || "Something went wrong. Please try again.";
  }
  return e instanceof Error ? e.message : "Something went wrong. Please try again.";
}
