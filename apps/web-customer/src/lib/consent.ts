export const CHANNELS = ["email", "whatsapp", "push", "sms"] as const;
export const PURPOSES = ["marketing", "service"] as const;
export type Channel = (typeof CHANNELS)[number];
export type Purpose = (typeof PURPOSES)[number];

export interface ConsentRow { merchant_id: string | null; channel: string; purpose: string; granted: boolean; updated_at?: string }

/** Server default: no record = marketing OFF, service messages ON. */
export function effectiveConsent(rows: ConsentRow[] | null | undefined, channel: string, purpose: string): boolean {
  const row = (rows ?? []).find((r) => !r.merchant_id && r.channel === channel && r.purpose === purpose);
  return row ? row.granted : purpose === "service";
}

export function withConsent(rows: ConsentRow[], channel: string, purpose: string, granted: boolean): ConsentRow[] {
  const rest = rows.filter((r) => !(!r.merchant_id && r.channel === channel && r.purpose === purpose));
  return [...rest, { merchant_id: null, channel, purpose, granted }];
}

export const CHANNEL_INFO: Record<Channel, string> = {
  email: "Email",
  whatsapp: "WhatsApp",
  push: "App notifications",
  sms: "SMS",
};
export const PURPOSE_INFO: Record<Purpose, { title: string; help: string }> = {
  marketing: { title: "Offers & promotions", help: "Deals, vouchers and news from restaurants. Off unless you turn it on." },
  service: { title: "Order & booking updates", help: "Confirmations, queue calls, receipts and changes to your bookings." },
};
