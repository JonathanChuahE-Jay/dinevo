export const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export const isUuid = (s: string) => UUID_RE.test(s.trim());

export type CaseStatus = "in_progress" | "resolved" | "rejected";

export function validateResolution(status: CaseStatus, resolution: string): string | null {
  if ((status === "resolved" || status === "rejected") && !resolution.trim()) return "A resolution note is required when resolving or rejecting a case.";
  return null;
}

export function validateReason(reason: string): string | null {
  return reason.trim() ? null : "A reason is required.";
}
