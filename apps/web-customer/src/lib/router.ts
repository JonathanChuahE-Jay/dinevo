export type RestaurantSection = "" | "book" | "queue" | "gift" | "plans" | "catering" | "message";
export type WalletTab = "rewards" | "gift" | "subs" | "deals";

export type Route =
  | { name: "discover"; q?: string }
  | { name: "restaurant"; id: string; section: RestaurantSection }
  | { name: "foryou" }
  | { name: "group"; code?: string }
  | { name: "reservations" }
  | { name: "reservation"; token: string }
  | { name: "queue"; token: string }
  | { name: "wallet"; tab: WalletTab }
  | { name: "messages"; id?: string }
  | { name: "orders" }
  | { name: "review"; orderId?: string }
  | { name: "privacy" }
  | { name: "profile" }
  | { name: "catering" }
  | { name: "jobs" }
  | { name: "me" }
  | { name: "notfound"; path: string };

const SECTIONS: RestaurantSection[] = ["book", "queue", "gift", "plans", "catering", "message"];
const TABS: WalletTab[] = ["rewards", "gift", "subs", "deals"];

function dec(s: string): string {
  try { return decodeURIComponent(s); } catch { return s; }
}

export function parseHash(hash: string): Route {
  const h = hash.replace(/^#/, "");
  const qi = h.indexOf("?");
  const path = qi >= 0 ? h.slice(0, qi) : h;
  const query = new URLSearchParams(qi >= 0 ? h.slice(qi + 1) : "");
  const seg = path.split("/").filter(Boolean).map(dec);
  const [a, b, c] = seg;
  switch (a) {
    case undefined:
    case "discover":
      return { name: "discover", q: query.get("q") || undefined };
    case "restaurant":
      if (!b) return { name: "discover" };
      return { name: "restaurant", id: b, section: SECTIONS.includes(c as RestaurantSection) ? (c as RestaurantSection) : "" };
    case "foryou": return { name: "foryou" };
    case "group": return { name: "group", code: b };
    case "reservations": return { name: "reservations" };
    case "reservation": return b ? { name: "reservation", token: b } : { name: "reservations" };
    case "queue": return b ? { name: "queue", token: b } : { name: "reservations" };
    case "wallet": return { name: "wallet", tab: TABS.includes(b as WalletTab) ? (b as WalletTab) : "rewards" };
    case "messages": return { name: "messages", id: b };
    case "orders": return { name: "orders" };
    case "review": return { name: "review", orderId: b };
    case "privacy": return { name: "privacy" };
    case "profile": return { name: "profile" };
    case "catering": return { name: "catering" };
    case "jobs": return { name: "jobs" };
    case "me": return { name: "me" };
    default: return { name: "notfound", path };
  }
}

const e = encodeURIComponent;

export function toHash(r: Route): string {
  switch (r.name) {
    case "discover": return r.q ? `#/discover?q=${e(r.q)}` : "#/discover";
    case "restaurant": return `#/restaurant/${e(r.id)}${r.section ? "/" + r.section : ""}`;
    case "group": return r.code ? `#/group/${e(r.code)}` : "#/group";
    case "reservation": return `#/reservation/${e(r.token)}`;
    case "queue": return `#/queue/${e(r.token)}`;
    case "wallet": return r.tab === "rewards" ? "#/wallet" : `#/wallet/${r.tab}`;
    case "messages": return r.id ? `#/messages/${e(r.id)}` : "#/messages";
    case "review": return r.orderId ? `#/review/${e(r.orderId)}` : "#/review";
    case "notfound": return "#/discover";
    default: return `#/${r.name}`;
  }
}

export type TabId = "discover" | "foryou" | "book" | "wallet" | "me";

export function tabOf(r: Route): TabId {
  switch (r.name) {
    case "discover": case "restaurant": return "discover";
    case "foryou": case "group": return "foryou";
    case "reservations": case "reservation": case "queue": return "book";
    case "wallet": return "wallet";
    default: return "me";
  }
}
