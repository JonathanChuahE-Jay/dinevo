import { describe, expect, it } from "vitest";
import { priceOrder, round5, unitPrice, validateSelection, type CartLine } from "./pricing";
import { formatMoney, parseMoney } from "./money";
import type { MenuItem } from "./types";

// These vectors are the same as TestPrice in apps/api/internal/order/pricing_test.go.
describe("priceOrder (mirror of Go engine)", () => {
  const cfg = (tax = 0, svc = 0, incl = false, rounding = false) => ({ taxRateBps: tax, serviceChargeBps: svc, taxInclusive: incl, rounding });
  it("plain", () => expect(priceOrder(1000, {}, cfg())).toEqual({ subtotal: 1000, discount: 0, service: 0, tax: 0, rounding: 0, total: 1000 }));
  it("sst6", () => expect(priceOrder(1000, {}, cfg(600)).total).toBe(1060));
  it("svc10+sst6", () => { const t = priceOrder(1000, {}, cfg(600, 1000)); expect([t.service, t.tax, t.total]).toEqual([100, 66, 1166]); });
  it("rounding", () => { const t = priceOrder(1000, {}, cfg(600, 1000, false, true)); expect([t.rounding, t.total]).toEqual([-1, 1165]); });
  it("fixed discount", () => { const t = priceOrder(1000, { fixedCents: 200 }, cfg(600)); expect([t.discount, t.tax, t.total]).toEqual([200, 48, 848]); });
  it("discount capped", () => { const t = priceOrder(500, { fixedCents: 900 }, cfg(600)); expect([t.discount, t.total]).toEqual([500, 0]); });
  it("percent discount", () => { const t = priceOrder(1999, { percentBps: 1000 }, cfg()); expect([t.discount, t.total]).toEqual([200, 1799]); });
  it("inclusive", () => { const t = priceOrder(1060, {}, cfg(600, 0, true)); expect([t.tax, t.total]).toEqual([60, 1060]); });
  it("empty", () => expect(priceOrder(0, {}, cfg(600, 0, false, true)).total).toBe(0));
  it("round5", () => { for (const [i, o] of [[0,0],[1,0],[2,0],[3,5],[4,5],[5,5],[7,5],[8,10],[1234,1235],[1232,1230]]) expect(round5(i)).toBe(o); });
  it("total is always a multiple of 5 with rounding on", () => {
    for (let s = 0; s < 5000; s += 37) for (const t of [0, 600, 800]) for (const v of [0, 1000]) {
      const r = priceOrder(s, { percentBps: 500 }, cfg(t, v, false, true));
      expect(r.total % 5).toBe(0);
    }
  });
});

const item: MenuItem = {
  id: "i", category_id: null, name: "Latte", description: "", base_price_cents: 1000, station_id: null, image_url: "", active: true,
  allergens: { status: "unknown", allergens: [], cross_contact: [], ingredients_text: "" },
  variants: [{ id: "v1", name: "Large", price_delta_cents: 200, active: true }],
  modifier_groups: [{ id: "g", name: "Milk", min_select: 1, max_select: 1, modifiers: [{ id: "m1", name: "Oat", price_delta_cents: 150, active: true }, { id: "m2", name: "Soy", price_delta_cents: 100, active: true }] }],
};
describe("cart lines", () => {
  const line = (over: Partial<CartLine> = {}): CartLine => ({ id: "l", item, qty: 1, modifierIds: [], note: "", ...over });
  it("prices variants and modifiers", () => expect(unitPrice(line({ variantId: "v1", modifierIds: ["m1"] }))).toBe(1350));
  it("uses branch price when present", () => expect(unitPrice(line({ item: { ...item, price_cents: 900, variants: [], modifier_groups: [] } }))).toBe(900));
  it("validates", () => {
    expect(validateSelection(item, undefined, [])).toMatch(/size/);
    expect(validateSelection(item, "v1", [])).toMatch(/Milk/);
    expect(validateSelection(item, "v1", ["m1", "m2"])).toMatch(/at most/);
    expect(validateSelection(item, "v1", ["m1"])).toBeNull();
  });
});
describe("money", () => {
  it("formats", () => { expect(formatMoney(3090)).toBe("RM30.90"); expect(formatMoney(-5)).toBe("-RM0.05"); expect(formatMoney(123456789)).toBe("RM1,234,567.89"); });
  it("parses", () => { expect(parseMoney("12.5")).toBe(1250); expect(parseMoney("RM 0.05")).toBe(5); expect(parseMoney("abc")).toBeNull(); expect(parseMoney("1.234")).toBeNull(); });
});
