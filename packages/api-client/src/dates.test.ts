import { describe, expect, it } from "vitest";
import { businessDay, daysAgo, clockTime } from "./dates";

describe("business day (Asia/Kuala_Lumpur)", () => {
  it("00:30 Malaysian time is the NEW day even though UTC is still the previous day", () => {
    const t = new Date("2026-12-02T16:30:00Z"); // = 2026-12-03 00:30 +08
    expect(t.toISOString().slice(0, 10)).toBe("2026-12-02"); // the bug this guards against
    expect(businessDay(t)).toBe("2026-12-03");
  });
  it("23:30 Malaysian time is still the same day", () => {
    expect(businessDay(new Date("2026-12-03T15:30:00Z"))).toBe("2026-12-03");
  });
  it("daysAgo steps in whole business days across month and year ends", () => {
    const t = new Date("2027-01-01T00:10:00+08:00");
    expect(daysAgo(0, t)).toBe("2027-01-01");
    expect(daysAgo(1, t)).toBe("2026-12-31");
    expect(daysAgo(29, t)).toBe("2026-12-03");
    expect(daysAgo(-1, t)).toBe("2027-01-02");
  });
  it("clockTime is rendered in the platform zone regardless of the machine zone", () => {
    expect(clockTime(new Date("2026-12-02T16:30:00Z"))).toBe("00:30");
  });
});
