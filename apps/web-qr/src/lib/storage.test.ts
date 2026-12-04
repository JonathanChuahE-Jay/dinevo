import { describe, expect, it } from "vitest";
import { cooldownRemaining, parseTokenFromPath, secretKey } from "./storage";

describe("storage helpers", () => {
  it("parses table tokens", () => {
    expect(parseTokenFromPath("/t/abc123")).toBe("abc123");
    expect(parseTokenFromPath("/t/abc123/")).toBe("abc123");
    expect(parseTokenFromPath("/t/")).toBeNull();
    expect(parseTokenFromPath("/")).toBeNull();
    expect(parseTokenFromPath("/x/abc")).toBeNull();
  });
  it("uses the documented session key", () => {
    expect(secretKey("tok")).toBe("ros.qr.tok");
  });
  it("call-staff cooldown is 60s", () => {
    expect(cooldownRemaining(0, 1000)).toBe(0);
    expect(cooldownRemaining(1000, 1000)).toBe(60000);
    expect(cooldownRemaining(1000, 31000)).toBe(30000);
    expect(cooldownRemaining(1000, 61000)).toBe(0);
  });
});
