import { describe, expect, it } from "vitest";
import { parseHash, toHash, tabOf } from "./router";
import { verdictView, normalizeVerdict, isBlocking } from "./allergens";
import { createProfileStore, normalizeProfile } from "./profile";
import { effectiveConsent, withConsent } from "./consent";
import { createAttempt } from "./attempt";
import { depositRefundable, depositTotal, formatCountdown, giftAmountValid, parseMoneyInput, stampProgress } from "./format";

describe("router", () => {
  it("round-trips routes", () => {
    for (const h of ["#/discover", "#/restaurant/abc/book", "#/wallet/gift", "#/queue/tok", "#/messages/9", "#/review/o1"]) expect(toHash(parseHash(h))).toBe(h);
  });
  it("falls back for unknown paths and missing ids", () => {
    expect(parseHash("#/nope").name).toBe("notfound");
    expect(parseHash("#/restaurant").name).toBe("discover");
    expect(parseHash("#/wallet/bogus")).toEqual({ name: "wallet", tab: "rewards" });
  });
  it("maps routes to tabs", () => { expect(tabOf(parseHash("#/queue/x"))).toBe("book"); expect(tabOf(parseHash("#/privacy"))).toBe("me"); });
});

describe("allergen display never says safe", () => {
  it("unknown is amber 'not confirmed', never green", () => {
    const v = verdictView("unknown");
    expect(v.tone).toBe("amber");
    expect(v.label.toLowerCase()).toContain("not confirmed");
  });
  it("uses SVG icon names while retaining severity and fail-closed semantics", () => {
    expect(verdictView("contains")).toMatchObject({ icon: "shield-alert", tone: "red", severity: 3 });
    expect(verdictView("may_contain")).toMatchObject({ icon: "alert-triangle", tone: "orange", severity: 2 });
    expect(verdictView("no_declared_allergen")).toMatchObject({ icon: "check", tone: "green", severity: 0 });
    for (const input of ["unknown", "unexpected", null, undefined]) {
      expect(verdictView(input)).toMatchObject({ icon: "circle-help", tone: "amber", severity: 1, verdict: "unknown" });
    }
  });
  it("no verdict wording uses the word safe", () => {
    for (const x of ["no_declared_allergen", "contains", "may_contain", "unknown", "garbage", undefined]) expect(verdictView(x).label.toLowerCase()).not.toMatch(/\bsafe\b/);
  });
  it("garbage input is treated as unknown (fail closed)", () => { expect(normalizeVerdict("totally_fine")).toBe("unknown"); expect(normalizeVerdict(null)).toBe("unknown"); });
  it("contains/unknown block ordering hints, declared-none does not", () => {
    expect(isBlocking("contains")).toBe(true);
    expect(isBlocking("no_declared_allergen")).toBe(false);
  });
});

describe("profile store", () => {
  const mem = () => { const m = new Map<string, string>(); return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k) }; };
  it("persists and survives corrupt storage", () => {
    const s = mem();
    const st = createProfileStore(s);
    st.update((p) => ({ ...p, allergens: ["egg"] }));
    expect(createProfileStore(s).get().allergens).toEqual(["egg"]);
    s.setItem("ros.profile", "{not json");
    expect(createProfileStore(s).get().allergens).toEqual([]);
  });
  it("drops unknown allergen codes", () => { expect(normalizeProfile({ allergens: ["egg", "unicorn"], diet: ["vegan", 5] }).allergens).toEqual(["egg"]); });
});

describe("consent", () => {
  it("defaults: marketing off, service on", () => {
    expect(effectiveConsent([], "email", "marketing")).toBe(false);
    expect(effectiveConsent([], "email", "service")).toBe(true);
  });
  it("withConsent replaces the matching row only", () => {
    const rows = withConsent(withConsent([], "email", "marketing", true), "push", "marketing", true);
    expect(effectiveConsent(withConsent(rows, "email", "marketing", false), "email", "marketing")).toBe(false);
    expect(effectiveConsent(rows, "push", "marketing")).toBe(true);
  });
});

describe("idempotency attempts", () => {
  it("reuses the id for the same action and renews after reset or change", () => {
    let n = 0; const a = createAttempt(() => `id${++n}`);
    expect(a.idFor("buy|50")).toBe("id1");
    expect(a.idFor("buy|50")).toBe("id1");
    expect(a.idFor("buy|60")).toBe("id2");
    a.reset();
    expect(a.idFor("buy|60")).toBe("id3");
  });
});

describe("money & dates", () => {
  it("parses RM input", () => { expect(parseMoneyInput("12.5")).toBe(1250); expect(parseMoneyInput("abc")).toBeNull(); });
  it("validates gift amounts", () => { expect(giftAmountValid(999)).toBe(false); expect(giftAmountValid(1000)).toBe(true); expect(giftAmountValid(200001)).toBe(false); });
  it("deposit total and 24h refund rule", () => {
    expect(depositTotal(1000, 4)).toBe(4000);
    const now = Date.parse("2026-12-02T10:00:00Z");
    expect(depositRefundable("2026-12-03T10:00:01Z", now)).toBe(true);
    expect(depositRefundable("2026-12-03T09:59:00Z", now)).toBe(false);
  });
  it("stamp progress and countdown", () => {
    expect(stampProgress(3, 10)).toMatchObject({ pct: 30, remaining: 7, complete: false });
    expect(stampProgress(10, 10).complete).toBe(true);
    expect(formatCountdown(125)).toBe("2:05");
  });
});
