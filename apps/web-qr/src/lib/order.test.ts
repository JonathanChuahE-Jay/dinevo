import { describe, expect, it } from "vitest";
import { statusInfo } from "./order";
import { PaymentAttempt } from "./paymentAttempt";
import { filterMenu } from "./menu";

describe("status", () => {
  it("maps statuses to guest labels", () => {
    expect(statusInfo("placed").label).toBe("Received");
    expect(statusInfo("accepted").label).toBe("Received");
    expect(statusInfo("preparing").label).toBe("Preparing");
    expect(statusInfo("ready").label).toBe("Ready");
    expect(statusInfo("served").label).toBe("Served");
  });
});

describe("PaymentAttempt", () => {
  it("reuses the id for the same attempt and issues a new one after reset", () => {
    const a = new PaymentAttempt();
    const k = PaymentAttempt.keyOf(undefined, "card", undefined);
    const id1 = a.idFor(k);
    expect(a.idFor(k)).toBe(id1);
    expect(a.idFor(PaymentAttempt.keyOf(undefined, "fpx", undefined))).not.toBe(id1);
    const id3 = a.idFor(k);
    a.reset();
    expect(a.idFor(k)).not.toBe(id3);
  });
});

describe("filterMenu", () => {
  const items = [
    { id: "1", category_id: "a", name: "Laksa", description: "spicy" },
    { id: "2", category_id: "b", name: "Tea", description: "" },
  ] as any[];
  it("filters by category and text", () => {
    expect(filterMenu(items, "", "a")).toHaveLength(1);
    expect(filterMenu(items, "TEA", "all").map((i) => i.id)).toEqual(["2"]);
    expect(filterMenu(items, "spicy", "all").map((i) => i.id)).toEqual(["1"]);
  });
});
