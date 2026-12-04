import type { GuestLine, GuestOrder, OrderStatus } from "./types";

export const isLineLive = (l: GuestLine) => l.status !== "cancelled" && l.status !== "void";

export const liveLines = (o: GuestOrder | null | undefined): GuestLine[] => (o?.lines ?? []).filter(isLineLive);

export const itemCount = (o: GuestOrder | null | undefined) => liveLines(o).reduce((n, l) => n + l.qty, 0);

export const isDraft = (o: GuestOrder | null | undefined) => !o || o.status === "draft";

export const isDead = (s: OrderStatus | undefined) => s === "cancelled" || s === "void";

export interface StatusInfo { label: string; detail: string; step: number; tone: "info" | "ok" | "warn" | "error" }

/** Guest-facing label for the order status. step: 1 Received, 2 Preparing, 3 Ready, 4 Served (0 = not sent). */
export function statusInfo(s: OrderStatus): StatusInfo {
  switch (s) {
    case "draft": return { label: "Not sent yet", detail: "Your order has not been sent to the kitchen.", step: 0, tone: "info" };
    case "placed": return { label: "Received", detail: "The kitchen has received your order.", step: 1, tone: "info" };
    case "accepted": return { label: "Received", detail: "The kitchen has accepted your order.", step: 1, tone: "info" };
    case "preparing": return { label: "Preparing", detail: "Your food is being prepared.", step: 2, tone: "info" };
    case "ready": return { label: "Ready", detail: "Your order is ready.", step: 3, tone: "ok" };
    case "served": return { label: "Served", detail: "Enjoy your meal!", step: 4, tone: "ok" };
    case "completed": return { label: "Completed", detail: "Thank you!", step: 4, tone: "ok" };
    case "cancelled": return { label: "Cancelled", detail: "This order was cancelled. Please ask staff.", step: 0, tone: "error" };
    case "void": return { label: "Voided", detail: "This order was voided. Please ask staff.", step: 0, tone: "error" };
    default: return { label: String(s), detail: "", step: 0, tone: "info" };
  }
}
