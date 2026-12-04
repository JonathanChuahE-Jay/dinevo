import { ApiError } from "@ros/api-client";

/** Human names for the add-on modules the API reports in `details.module`. */
export const MODULE_LABELS: Record<string, string> = {
  marketplace: "Marketplace", loyalty: "Loyalty & vouchers", campaigns: "Campaigns", messaging: "Messaging",
  reservations: "Reservations & queue", ai: "AI assistant", insights: "Insights", website: "Website builder",
  giftcards: "Gift cards", subscriptions: "Subscriptions", catering: "Catering & events", recruitment: "Recruitment",
  surplus: "Surplus food", procurement: "Procurement",
};

export const moduleLabel = (m: string) => MODULE_LABELS[m] ?? m;

export function notIncludedMessage(m: string | null): string {
  const name = m ? moduleLabel(m) : "required";
  return `Not included in your plan — ask your platform admin to enable the ${name} add-on.`;
}

/** Returns the module name when the error is a 402 module_not_included ("" when the API did not say which). */
export function moduleMissing(e: unknown): string | null {
  if (e instanceof ApiError && e.status === 402 && e.code === "module_not_included") {
    const d = e.details?.module;
    return typeof d === "string" ? d : "";
  }
  return null;
}

/** Server error codes → friendly text, shared by several screens. */
export const AI_ERRORS: Record<string, string> = {
  ai_quota: "You have reached today's AI limit. Try again tomorrow.",
  ai_unavailable: "The AI service is unavailable right now. Please try again shortly.",
};
export const BRANDING_ERRORS: Record<string, string> = {
  white_label_required: "Hiding the platform brand needs a white-label agreement. Ask your platform admin to enable white-label for your account, or leave “Hide platform brand” off.",
};
export const REVIEW_ERRORS: Record<string, string> = {
  not_flagged: "Only reviews flagged as abusive can be hidden. Use “Report to platform” first (or reply publicly instead).",
};
export const DOMAIN_ERRORS: Record<string, string> = {
  registrar_unavailable: "Domain purchase is not available yet — connect a domain you already own instead.",
  registrar_error: "The domain registrar could not be reached. Nothing was charged.",
  domain_taken: "That domain is already connected to a restaurant.",
};
export const EINVOICE_ERRORS: Record<string, string> = {
  einvoice_not_configured: "LHDN credentials and the signing certificate are not configured on this platform, so nothing was submitted. Your documents stay Pending until the platform admin finishes the LHDN setup.",
  einvoice_disabled: "E-invoicing is not enabled. Save your e-invoice settings with “Enable” ticked first.",
};

/** Turn any thrown value into an Error with a friendly message (402 module → "not in your plan"). */
export function explain(e: unknown, map: Record<string, string> = {}): Error {
  const m = moduleMissing(e);
  if (m !== null) return new Error(notIncludedMessage(m));
  if (e instanceof ApiError) {
    if (e.isNetwork) return new Error("Cannot reach the server");
    const text = map[e.code];
    if (text) return new Error(text);
    return e;
  }
  return e instanceof Error ? e : new Error(String(e));
}

/** Wrap an async action so failures surface through `explain` (use with `useAction().run`). */
export function guard<T>(fn: () => Promise<T>, map: Record<string, string> = {}): () => Promise<T> {
  return async () => {
    try { return await fn(); } catch (e) { throw explain(e, map); }
  };
}
