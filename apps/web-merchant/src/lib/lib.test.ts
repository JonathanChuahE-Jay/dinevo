import { describe, expect, it } from "vitest";
import { barLayout, mapeQuality, niceMax, summarize } from "./chart";
import { addDays, parseIntIn, percentToBps, splitList, ymd } from "./format";
import { adjustPayload, bookingSettingsPayload, campaignPayload, campaignResultText, cartLines, cartSet, collectPayload, consolidateDayPayload, loyaltyPayload, moveItem, poPayload, quotePayload, receivePayload, sitePayload, subscriptionPlanPayload, surplusOfferPayload, voucherPayload, webhookPayload, type Cart, type Listing } from "./payloads";
import { moduleMissing, notIncludedMessage } from "./errors";
import { ApiError } from "@ros/api-client";

const bad = (r: { ok: boolean }) => expect(r.ok).toBe(false);
const good = (r: { ok: boolean }) => expect(r.ok).toBe(true);

describe("money rules enforced client-side mirror the server", () => {
  const base = { enabled: true, points_per_rm: "1", point_value_cents: "1", stamp_min_spend: "", stamp_target: "0", stamp_reward: "", referral_bonus_points: "0", platform_rewards: false };
  it("rejects loyalty that mints money (points x value > 100 sen per RM)", () => {
    good(loyaltyPayload(base));
    bad(loyaltyPayload({ ...base, points_per_rm: "10", point_value_cents: "20" }));
    good(loyaltyPayload({ ...base, points_per_rm: "10", point_value_cents: "10" }));
  });
  it("rejects subscription plans that lose money", () => {
    good(subscriptionPlanPayload({ name: "A", price: "100", meals: "10", max_meal: "20", period_days: "30" }));
    bad(subscriptionPlanPayload({ name: "A", price: "10", meals: "30", max_meal: "15", period_days: "30" }));
  });
  it("surplus: price may not exceed original, window <= 12h and in the future", () => {
    const now = new Date("2026-12-02T10:00:00Z");
    const f = { branch_id: "b", title: "Bag", description: "", original: "20", price: "7", qty: "3", pickup_from: "2026-12-02T12:00", pickup_until: "2026-12-02T14:00" };
    good(surplusOfferPayload(f, new Date("2026-12-01T00:00:00Z")));
    bad(surplusOfferPayload({ ...f, price: "25" }, now));
    bad(surplusOfferPayload({ ...f, pickup_until: "2026-12-03T14:00" }, new Date("2026-12-01T00:00:00Z")));
    bad(surplusOfferPayload({ ...f, pickup_until: "2020-01-01T00:00" }, now));
  });
  it("quote: deposit cannot exceed the quote", () => { good(quotePayload("1500", "300")); bad(quotePayload("100", "200")); bad(quotePayload("0", "")); });
  it("vouchers: percent is basis points, fixed is sen", () => {
    const r = voucherPayload({ code: "save10", description: "", kind: "percent", value: "10", min_spend: "", max_uses: "", per_customer_limit: "", starts_at: "", expires_at: "" });
    expect(r.ok && r.value).toMatchObject({ code: "SAVE10", value: 1000, kind: "percent" });
    const f = voucherPayload({ code: "AB", description: "", kind: "fixed", value: "5", min_spend: "", max_uses: "", per_customer_limit: "", starts_at: "", expires_at: "" });
    expect(f.ok && f.value.value).toBe(500);
    bad(voucherPayload({ code: "x", description: "", kind: "fixed", value: "5", min_spend: "", max_uses: "", per_customer_limit: "", starts_at: "", expires_at: "" }));
  });
  it("points adjustment needs a reason and a non-zero amount", () => { bad(adjustPayload("0", "x")); bad(adjustPayload("5", " ")); good(adjustPayload("-5", "fix")); });
});

describe("validation", () => {
  it("booking rules: closing after opening, slot 10-240", () => {
    const f = { enabled: true, slot_minutes: "30", default_duration_min: "60", max_covers_per_slot: "20", max_party_size: "8", min_notice_minutes: "60", horizon_days: "30", deposit_per_head: "5.00", open_time: "11:00", close_time: "22:00", avg_turn_minutes: "10" };
    const r = bookingSettingsPayload(f); expect(r.ok && r.value.deposit_per_head_cents).toBe(500);
    bad(bookingSettingsPayload({ ...f, close_time: "10:00" })); bad(bookingSettingsPayload({ ...f, slot_minutes: "5" }));
  });
  it("website: subdomain/colour rules and section cap", () => {
    const f: any = { subdomain: "my-cafe", published: true, template: "modern", theme: { primary: "#112233", background: "#ffffff", text: "#000000", font: "system" }, sections: [], locales: ["en"], analytics_enabled: true };
    good(sitePayload(f)); bad(sitePayload({ ...f, subdomain: "-x-" })); bad(sitePayload({ ...f, theme: { ...f.theme, primary: "red" } })); bad(sitePayload({ ...f, locales: [] }));
    bad(sitePayload({ ...f, sections: Array.from({ length: 13 }, () => ({ type: "about", title: "", body: "" })) }));
  });
  it("webhooks must be https with at least one event", () => { good(webhookPayload("https://a.example/hook", ["order.paid"])); bad(webhookPayload("http://a.example", ["order.paid"])); bad(webhookPayload("https://a.example", [])); });
  it("consolidation only for days before today", () => { good(consolidateDayPayload("2026-12-01", "2026-12-02")); bad(consolidateDayPayload("2026-12-02", "2026-12-02")); });
  it("pickup code is normalised", () => { const r = collectPayload(" ab c-123 "); expect(r.ok && r.value.code).toBe("ABC-123"); bad(collectPayload("ab")); });
  it("campaign result text states how many were skipped for lack of consent", () => {
    expect(campaignResultText({ queued: 3, skipped_no_consent: 2 })).toMatch(/2 customers were skipped/);
    expect(campaignResultText({ queued: 1, skipped_no_consent: 0 })).toBe("1 message queued.");
    bad(campaignPayload({ name: "", kind: "manual", channel: "email", subject: "", body: "x", reengage_days: "30", voucher: "" }));
  });
});

describe("procurement cart", () => {
  const ls: Listing[] = [
    { id: "a", vendor_id: "v1", title: "Beans", unit: "kg", price_cents: 6500, min_qty: 2, stock_qty: 10 },
    { id: "b", vendor_id: "v2", title: "Mixer", unit: "unit", price_cents: 90000, min_qty: 1, stock_qty: null },
  ];
  it("enforces min qty, stock and a single vendor", () => {
    let c: Cart = cartSet({}, "a", 1); bad(poPayload("id", "", c, ls));
    c = cartSet({}, "a", 11); bad(poPayload("id", "", c, ls));
    c = { a: 4, b: 1 }; bad(poPayload("id", "", c, ls));
    const r = poPayload("id", "n", { a: 4 }, ls); expect(r.ok && r.value.lines).toEqual([{ listing_id: "a", qty: 4 }]);
    expect(cartLines({ a: 4 }, ls)[0].total).toBe(26000);
  });
  it("cartSet removes zero/negative lines", () => { expect(cartSet({ a: 2 }, "a", 0)).toEqual({}); expect(cartSet({}, "a", 2.9)).toEqual({ a: 2 }); });
  it("receiving skips blank rows but requires an ingredient when a quantity is given", () => {
    good(receivePayload("br", [{ title: "x", ingredient_id: "", qty: "" }]));
    bad(receivePayload("br", [{ title: "x", ingredient_id: "", qty: "5" }]));
    bad(receivePayload("br", [{ title: "x", ingredient_id: "i", qty: "0" }]));
  });
});

describe("helpers", () => {
  it("dates use local calendar parts and step by days", () => { expect(addDays("2026-12-31", 1)).toBe("2027-01-01"); expect(ymd(new Date(2026, 0, 5))).toBe("2026-01-05"); });
  it("parsers", () => { expect(parseIntIn("12", 1, 20)).toBe(12); expect(parseIntIn("1.5", 1, 20)).toBeNull(); expect(percentToBps("12.5")).toBe(1250); expect(splitList("a, b ,,c")).toEqual(["a", "b", "c"]); });
  it("chart helpers", () => {
    expect(niceMax(0)).toBeGreaterThan(0); expect(niceMax(87)).toBeGreaterThanOrEqual(87);
    const { bars } = barLayout([1, 2, 3], ["a", "b", "c"], 300, 100); expect(bars).toHaveLength(3);
    expect(summarize([1, 2, 3]).total).toBe(6); expect(mapeQuality(5).kind).toBe("ok"); expect(mapeQuality(80).kind).not.toBe("ok");
    expect(moveItem([1, 2, 3], 0, 2)).toEqual([2, 3, 1]);
  });
  it("402 module errors become a friendly 'not in your plan' message", () => {
    const e = new ApiError(402, "module_not_included", "x", { module: "ai" });
    expect(moduleMissing(e)).toBe("ai"); expect(notIncludedMessage("ai")).toMatch(/AI assistant/);
    expect(moduleMissing(new ApiError(402, "plan_limit", "x"))).toBeNull();
  });
});
