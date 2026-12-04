import { describe, expect, it } from "vitest";
import { centsToInput, clampWays, equalShares, parseAmounts, remainingCents, validateCustomSplit } from "./split";

describe("split helpers", () => {
  it("equal shares sum to the balance and spread remainder", () => {
    const s = equalShares(1000, 3);
    expect(s).toEqual([334, 333, 333]);
    expect(s.reduce((a, b) => a + b, 0)).toBe(1000);
  });
  it("clamps ways to 2..20", () => {
    expect(clampWays(1)).toBe(2);
    expect(clampWays(99)).toBe(20);
    expect(clampWays(NaN)).toBe(2);
    expect(equalShares(100, 50)).toHaveLength(20);
  });
  it("computes remaining", () => {
    const a = parseAmounts(["10.00", "5.50", ""]);
    expect(a).toEqual([1000, 550, null]);
    expect(remainingCents(2000, a)).toBe(450);
    expect(remainingCents(1000, parseAmounts(["7", "4"]))).toBe(-100);
  });
  it("validates custom splits", () => {
    expect(validateCustomSplit(1500, [1000, 500])).toBeNull();
    expect(validateCustomSplit(1500, [1000, 400])).toMatch(/full balance/);
    expect(validateCustomSplit(1500, [1000, 600])).toMatch(/more than the balance/);
    expect(validateCustomSplit(1500, [1500])).toMatch(/at least 2/);
    expect(validateCustomSplit(1500, [1500, null])).toMatch(/every share/);
    expect(validateCustomSplit(1000, [1000, 0])).toMatch(/more than zero/);
    expect(validateCustomSplit(1000, [-100, 1100])).toMatch(/more than zero/);
  });
  it("rejects invalid typed amounts", () => {
    expect(parseAmounts(["abc"])).toEqual([null]);
    expect(validateCustomSplit(1000, parseAmounts(["5.00", "x"]))).toMatch(/every share/);
  });
  it("formats cents for inputs", () => {
    expect(centsToInput(1234)).toBe("12.34");
    expect(centsToInput(5)).toBe("0.05");
  });
});
