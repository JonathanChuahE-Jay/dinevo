import { newId } from "@ros/api-client";
import { api } from "./api";
import type { GuestOrder, NewLine, PayMethod, PayResult, QrInfo, SessionState, SplitRequest } from "./types";

/**
 * Incremented whenever a mutating call completes. The poller drops any response
 * that started before the latest mutation so a stale snapshot never overwrites it.
 */
let epoch = 0;
export const currentEpoch = () => epoch;
const bump = <T,>(v: T): T => { epoch++; return v; };

const base = (secret: string) => `/qr/session/${encodeURIComponent(secret)}`;

export const fetchQr = (token: string) => api.get<QrInfo>(`/qr/${encodeURIComponent(token)}`);
export const fetchSession = (secret: string) => api.get<SessionState>(base(secret));

export const addLines = (secret: string, lines: NewLine[]) =>
  api.post<GuestOrder>(`${base(secret)}/lines`, { lines }).then(bump);

/** The server may reply with the order or with an empty body; callers re-poll when null. */
export async function removeLine(secret: string, lineId: string): Promise<GuestOrder | null> {
  const r = await api.del<GuestOrder | null>(`${base(secret)}/lines/${encodeURIComponent(lineId)}`);
  bump(r);
  return r && Array.isArray((r as GuestOrder).lines) ? r : null;
}

export const submitOrder = (secret: string) => api.post<GuestOrder>(`${base(secret)}/submit`).then(bump);

export const createSplits = (secret: string, req: SplitRequest) => api.post<GuestOrder>(`${base(secret)}/splits`, req).then(bump);

export function pay(secret: string, b: { id: string; method: PayMethod; amount_cents?: number; split_id?: string; reference?: string }) {
  return api.post<PayResult>(`${base(secret)}/pay`, b).then(bump);
}

export const callStaff = (secret: string) => api.post<{ ok: boolean; throttled?: boolean }>(`${base(secret)}/call-staff`);

export { newId };
