import { describe, expect, it } from "vitest";
import { csvCell, parseCsv, toCsv } from "./csv";
import { parseGatewayReport } from "./reconcile";
import { rewardPaybackPercent, validateRewardRule } from "./rewards";
import { percentToBps, rewardSumIsBalanced, settlementTotals, validateBillingMonth, validatePayoutRef, validateSettlementRange, type SettlementRow } from "./settlements";
import { auditToCsv, filterAudit, type AuditRow } from "./audit";
import { isUuid, validateReason, validateResolution } from "./moderation";
import { ageLabel, isNotificationBacklogStale } from "./health";
import { formatBps, parseCommissionOverride } from "./merchant";

describe("csv", () => {
  it("parses quotes, embedded commas/newlines, CRLF, BOM and skips blank lines", () => {
    expect(parseCsv('\uFEFFa,b\r\n"x,1","he said ""hi"""\r\n\r\n"l1\nl2",z\n')).toEqual([["a", "b"], ["x,1", 'he said "hi"'], ["l1\nl2", "z"]]);
  });
  it("escapes cells and neutralises formulas", () => {
    expect(csvCell('a,"b"')).toBe('"a,""b"""');
    expect(csvCell("=SUM(A1)")).toBe("'=SUM(A1)");
    expect(csvCell(-5)).toBe("-5");
    expect(csvCell(null)).toBe("");
    expect(toCsv(["a", "b"], [[1, "x"]])).toBe("a,b\r\n1,x\r\n");
  });
});

describe("parseGatewayReport", () => {
  it("parses CSV with columns in any order", () => {
    const r = parseGatewayReport("kind,amount_cents,provider_ref,provider\ncharge,2500,pi_1,stripe\nrefund,500,re_1,stripe\n");
    expect(r.errors).toEqual([]);
    expect(r.reports).toEqual([{ provider: "stripe", provider_ref: "pi_1", amount_cents: 2500, kind: "charge" }, { provider: "stripe", provider_ref: "re_1", amount_cents: 500, kind: "refund" }]);
  });
  it("parses JSON arrays incl. numeric amounts and kind case", () => {
    const r = parseGatewayReport(JSON.stringify([{ provider: "p", provider_ref: "r", amount_cents: 100, kind: "CHARGE" }]));
    expect(r.errors).toEqual([]);
    expect(r.reports[0].kind).toBe("charge");
  });
  it("reports row-level errors without accepting bad rows", () => {
    const r = parseGatewayReport("provider,provider_ref,amount_cents,kind\nstripe,pi_1,12.5,charge\nstripe,,100,charge\nstripe,pi_3,100,chargeback\nstripe,pi_4,-5,charge\nok,ref,1,charge");
    expect(r.reports).toHaveLength(1);
    expect(r.errors).toHaveLength(4);
    expect(r.errors[0]).toMatch(/^Row 2/);
  });
  it("rejects missing columns, bad JSON, non-array JSON and empty input", () => {
    expect(parseGatewayReport("provider,amount_cents\nx,1").errors[0]).toMatch(/Missing CSV column.*provider_ref.*kind/);
    expect(parseGatewayReport("[{oops").errors[0]).toMatch(/Invalid JSON/);
    expect(parseGatewayReport('{"a":1}').errors[0]).toMatch(/array/);
    expect(parseGatewayReport("  ").errors).toHaveLength(1);
    expect(parseGatewayReport("provider,provider_ref,amount_cents,kind\n").errors[0]).toMatch(/no rows/);
  });
  it("enforces the 5000 row limit", () => {
    const rows = Array.from({ length: 5001 }, (_, i) => ({ provider: "p", provider_ref: `r${i}`, amount_cents: 1, kind: "charge" }));
    expect(parseGatewayReport(JSON.stringify(rows)).errors.join()).toMatch(/Too many rows/);
  });
});

describe("validateRewardRule", () => {
  it("accepts rules up to 100 cents back per RM", () => {
    expect(validateRewardRule(10, 10)).toBeNull();
    expect(validateRewardRule(1, 1)).toBeNull();
    expect(validateRewardRule(0, 0)).toBeNull();
    expect(validateRewardRule(0.1, 1000)).toBeNull();
  });
  it("rejects over-100, negative and non-finite", () => {
    expect(validateRewardRule(10, 10.01)).toMatch(/more than the 100 cents/);
    expect(validateRewardRule(101, 1)).not.toBeNull();
    expect(validateRewardRule(-1, 1)).toMatch(/negative/);
    expect(validateRewardRule(NaN, 1)).toMatch(/number/);
  });
  it("computes payback percent", () => { expect(rewardPaybackPercent(5, 10)).toBe(50); });
});

const row = (o: Partial<SettlementRow>): SettlementRow => ({ id: "x", period_start: "2025-01-01", period_end: "2025-01-31", gross_online_cents: 0, refunds_cents: 0, other_online_cents: 0, reward_net_cents: 0, commission_cents: 0, subscription_cents: 0, net_payout_cents: 0, status: "pending", ...o });

describe("settlements", () => {
  it("sums totals and checks reward balance", () => {
    const rows = [row({ gross_online_cents: 1000, reward_net_cents: 50, commission_cents: 100, net_payout_cents: 950 }), row({ gross_online_cents: 500, reward_net_cents: -50, refunds_cents: 20, net_payout_cents: 430 })];
    expect(settlementTotals(rows)).toMatchObject({ gross: 1500, refunds: 20, reward: 0, commission: 100, net: 1380, count: 2 });
    expect(rewardSumIsBalanced(rows)).toBe(true);
    expect(rewardSumIsBalanced([...rows, row({ reward_net_cents: 1 })])).toBe(false);
    expect(rewardSumIsBalanced([])).toBe(true);
  });
  it("validates ranges like the server", () => {
    expect(validateSettlementRange("2025-01-01", "2025-01-31")).toBeNull();
    expect(validateSettlementRange("2025-01-01", "2025-04-04")).toBeNull(); // 93 days
    expect(validateSettlementRange("2025-01-01", "2025-04-05")).toMatch(/93/);
    expect(validateSettlementRange("2025-02-01", "2025-01-01")).toMatch(/before/);
    expect(validateSettlementRange("", "2025-01-01")).toMatch(/both/);
    expect(validateSettlementRange("2025-02-30", "2025-03-01")).toMatch(/both/);
  });
  it("validates month, payout ref and percent->bps", () => {
    expect(validateBillingMonth("2025-12")).toBeNull();
    expect(validateBillingMonth("2025-13")).not.toBeNull();
    expect(validatePayoutRef("  ")).not.toBeNull();
    expect(validatePayoutRef("TRF123")).toBeNull();
    expect(percentToBps("8", 2500)).toBe(800);
    expect(percentToBps("6.5", 2500)).toBe(650);
    expect(percentToBps("26", 2500)).toBeNull();
    expect(percentToBps("abc", 2500)).toBeNull();
  });
});

const audit: AuditRow[] = [
  { id: 1, action: "admin.settlement.paid", entity_type: "settlement", entity_id: "s1", created_at: "2025-01-01T00:00:00Z", merchant_id: "aaaa-1111" },
  { id: 2, action: "admin.commission", entity_type: "merchant", entity_id: "m1", created_at: "2025-01-02T00:00:00Z", merchant_id: "bbbb-2222" },
  { id: 3, action: "admin.customer.status", entity_type: "customer", entity_id: "c1", created_at: "2025-01-03T00:00:00Z", merchant_id: null },
];
const names = (id: string) => ({ "aaaa-1111": "Nasi Kandar, Bhd", "bbbb-2222": "Cafe Two" } as Record<string, string>)[id];

describe("audit", () => {
  it("filters by action, merchant id or name, and both", () => {
    expect(filterAudit(audit, { action: "", merchant: "" }, names)).toHaveLength(3);
    expect(filterAudit(audit, { action: "SETTLEMENT", merchant: "" }, names).map((r) => r.id)).toEqual([1]);
    expect(filterAudit(audit, { action: "", merchant: "cafe" }, names).map((r) => r.id)).toEqual([2]);
    expect(filterAudit(audit, { action: "", merchant: "aaaa" }, names).map((r) => r.id)).toEqual([1]);
    expect(filterAudit(audit, { action: "admin.commission", merchant: "aaaa" }, names)).toEqual([]);
  });
  it("exports CSV with escaping and merchant names", () => {
    const csv = auditToCsv(audit.slice(0, 1), names);
    const [h, l] = csv.trim().split("\r\n");
    expect(h).toBe("id,created_at,action,entity_type,entity_id,merchant_id,merchant_name,actor_user_id");
    expect(l).toBe('1,2025-01-01T00:00:00Z,admin.settlement.paid,settlement,s1,aaaa-1111,"Nasi Kandar, Bhd",');
    expect(auditToCsv([], names).trim()).toBe(h);
  });
});

describe("moderation / health / merchant helpers", () => {
  it("validates", () => {
    expect(isUuid("123e4567-e89b-12d3-a456-426614174000")).toBe(true);
    expect(isUuid("nope")).toBe(false);
    expect(validateResolution("resolved", " ")).not.toBeNull();
    expect(validateResolution("rejected", "")).not.toBeNull();
    expect(validateResolution("in_progress", "")).toBeNull();
    expect(validateResolution("resolved", "refunded")).toBeNull();
    expect(validateReason("")).not.toBeNull();
    expect(validateReason("spam")).toBeNull();
  });
  it("formats ages and staleness", () => {
    const now = Date.parse("2025-01-01T01:00:00Z");
    expect(ageLabel(null, now)).toBe("—");
    expect(ageLabel("garbage", now)).toBe("—");
    expect(ageLabel("2025-01-01T00:59:30Z", now)).toBe("30s");
    expect(ageLabel("2025-01-01T00:56:40Z", now)).toBe("3m 20s");
    expect(ageLabel("2024-12-31T22:55:00Z", now)).toBe("2h 5m");
    expect(isNotificationBacklogStale("2025-01-01T00:44:00Z", now)).toBe(true);
    expect(isNotificationBacklogStale("2025-01-01T00:50:00Z", now)).toBe(false);
    expect(isNotificationBacklogStale(null, now)).toBe(false);
  });
  it("parses commission override", () => {
    expect(parseCommissionOverride("")).toEqual({ ok: true, bps: null });
    expect(parseCommissionOverride("0")).toEqual({ ok: true, bps: 0 });
    expect(parseCommissionOverride("7.5")).toEqual({ ok: true, bps: 750 });
    expect(parseCommissionOverride("30")).toEqual({ ok: true, bps: 3000 });
    expect(parseCommissionOverride("30.01").ok).toBe(false);
    expect(parseCommissionOverride("-1").ok).toBe(false);
    expect(parseCommissionOverride("x").ok).toBe(false);
    expect(formatBps(750)).toBe("7.5%"); expect(formatBps(800)).toBe("8%"); expect(formatBps(null)).toBe("—");
  });
});
