import { describe, expect, it } from "vitest";
import { allergenText } from "./allergens";

describe("allergenText", () => {
  it("declared lists allergens and cross-contact", () => {
    const t = allergenText({ status: "declared", allergens: ["egg", "milk"], cross_contact: ["nuts"] });
    expect(t.primary).toBe("Contains: egg, milk");
    expect(t.secondary).toBe("May contain: nuts");
  });
  it("declared without cross contact", () => {
    expect(allergenText({ status: "declared", allergens: ["soy"], cross_contact: [] })).toMatchObject({ primary: "Contains: soy", secondary: undefined });
  });
  it("not_declared", () => {
    expect(allergenText({ status: "not_declared", allergens: [], cross_contact: [] }).primary).toBe("No declared allergens");
  });
  it("unknown never implies safe", () => {
    const t = allergenText({ status: "unknown", allergens: [], cross_contact: [] });
    expect(t.primary).toBe("Allergens: not confirmed \u2014 ask staff");
    expect(t.tone).toBe("unknown");
  });
  it("missing data is treated as unknown", () => {
    expect(allergenText(undefined).tone).toBe("unknown");
  });
  it("declared with nothing listed is treated as unknown", () => {
    expect(allergenText({ status: "declared", allergens: [], cross_contact: [] }).tone).toBe("unknown");
  });
});
