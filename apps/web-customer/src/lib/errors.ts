import { ApiError } from "@ros/api-client";

export class AuthCancelled extends Error {
  constructor() { super("Sign-in cancelled"); this.name = "AuthCancelled"; }
}

export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.isNetwork) return "Cannot reach the server. Check your connection and try again.";
    return e.message || `Request failed (${e.status})`;
  }
  return e instanceof Error ? e.message : String(e);
}

export const isUnauthorized = (e: unknown) => e instanceof ApiError && e.status === 401;
