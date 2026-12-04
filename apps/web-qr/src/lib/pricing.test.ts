import { describe, expect, it } from "vitest";
import type { MenuItem } from "./types";
import { groupHint, previewLineTotal, previewUnitPrice, validateSelection } from "./pricing";

const item: MenuItem = {
  id: "i", category_id: "c", name: "Noodles", base_price_cents: 1000, price_cents: 1200, available: true,
  allergens: { status: "unknown", allergens: [], cross_contact: [] },
  variants: [
    { id: "v1", name: "Small", price_delta_cents: 0, active: true },
    { id: "v2", name: "Large", price_delta_cents: 300, active: true },
    { id: "v3", name: "Old", price_delta_cents: 999, active: false },
  ],
  modifier_groups: [
    { id: "g1", name: "Toppings", min_select: 0, max_select: 2, modifiers: [
      { id: "m1", name: "Egg", price_delta_cents: 150, active: true },
      { id: "m2", name: "Tofu", price_delta_cents: 100, active: true },
      { id: "m3", name: "Prawn", price_delta_cents: 400, active: true },
    ] },
    { id: "g2", name: "Spice", min_select: 1, max_select: 1, modifiers: [
      { id: "m4", name: "Mild", price_delta_cents: 0, active: true },
      { id: "m5", name: "Hot", price_delta_cents: 0, active: true },
    ] },
  ],
};

describe("price preview", () => {
  it("adds variant and modifier deltas to the branch price", () => {
    expect(previewUnitPrice(item, null, [])).toBe(1200);
    expect(previewUnitPrice(item, "v2", ["m1", "m2"])).toBe(1200 + 300 + 150 + 100);
  });
  it("multiplies by qty", () => {
    expect(previewLineTotal(item, "v2", ["m3"], 3)).toBe((1200 + 300 + 400) * 3);
  });
});

describe("selection validation", () => {
  it("requires a variant when active variants exist", () => {
    expect(validateSelection(item, null, { g2: ["m4"] })).toMatch(/choose an option/i);
    expect(validateSelection(item, "v3", { g2: ["m4"] })).toMatch(/choose an option/i); // inactive
  });
  it("enforces min and max", () => {
    expect(validateSelection(item, "v1", {})).toMatch(/Spice/);
    expect(validateSelection(item, "v1", { g2: ["m4"], g1: ["m1", "m2", "m3"] })).toMatch(/at most 2/);
    expect(validateSelection(item, "v1", { g2: ["m4"], g1: ["m1", "m2"] })).toBeNull();
  });
  it("describes groups", () => {
    expect(groupHint(item.modifier_groups[0])).toBe("Choose up to 2 (optional)");
    expect(groupHint(item.modifier_groups[1])).toBe("Choose 1 (required)");
  });
});
