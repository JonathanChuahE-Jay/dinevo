import { parseCsv } from "./csv";

export interface GatewayReport { provider: string; provider_ref: string; amount_cents: number; kind: "charge" | "refund" }
export interface ParseResult { reports: GatewayReport[]; errors: string[] }

export const MAX_REPORTS = 5000;
const COLUMNS = ["provider", "provider_ref", "amount_cents", "kind"] as const;

function normalise(raw: Record<string, unknown>, label: string, errors: string[]): GatewayReport | null {
  const provider = String(raw.provider ?? "").trim();
  const ref = String(raw.provider_ref ?? "").trim();
  const kind = String(raw.kind ?? "").trim().toLowerCase();
  const amtRaw = typeof raw.amount_cents === "number" ? String(raw.amount_cents) : String(raw.amount_cents ?? "").trim();
  const problems: string[] = [];
  if (!provider) problems.push("provider is empty");
  if (!ref) problems.push("provider_ref is empty");
  if (kind !== "charge" && kind !== "refund") problems.push(`kind must be charge or refund (got "${kind}")`);
  if (!/^\d+$/.test(amtRaw)) problems.push(`amount_cents must be a whole number of cents, zero or more (got "${amtRaw}")`);
  if (problems.length) { errors.push(`${label}: ${problems.join("; ")}`); return null; }
  return { provider, provider_ref: ref, amount_cents: Number(amtRaw), kind: kind as GatewayReport["kind"] };
}

/** Parse a gateway report pasted/uploaded as a JSON array or CSV (header: provider,provider_ref,amount_cents,kind). */
export function parseGatewayReport(text: string): ParseResult {
  const errors: string[] = [];
  const reports: GatewayReport[] = [];
  const t = text.trim();
  if (!t) return { reports, errors: ["The report is empty."] };

  if (t.startsWith("[") || t.startsWith("{")) {
    let data: unknown;
    try { data = JSON.parse(t); } catch (e) { return { reports, errors: [`Invalid JSON: ${(e as Error).message}`] }; }
    if (!Array.isArray(data)) return { reports, errors: ["JSON must be an array of report objects."] };
    data.forEach((item, i) => {
      if (!item || typeof item !== "object" || Array.isArray(item)) { errors.push(`Item ${i + 1}: must be an object`); return; }
      const r = normalise(item as Record<string, unknown>, `Item ${i + 1}`, errors);
      if (r) reports.push(r);
    });
  } else {
    const rows = parseCsv(t);
    const header = rows[0].map((h) => h.trim().toLowerCase());
    const missing = COLUMNS.filter((c) => !header.includes(c));
    if (missing.length) return { reports, errors: [`Missing CSV column(s): ${missing.join(", ")}. Expected header: ${COLUMNS.join(",")}`] };
    const idx = Object.fromEntries(COLUMNS.map((c) => [c, header.indexOf(c)])) as Record<(typeof COLUMNS)[number], number>;
    rows.slice(1).forEach((cells, i) => {
      const r = normalise({ provider: cells[idx.provider], provider_ref: cells[idx.provider_ref], amount_cents: cells[idx.amount_cents], kind: cells[idx.kind] }, `Row ${i + 2}`, errors);
      if (r) reports.push(r);
    });
  }
  if (reports.length === 0 && errors.length === 0) errors.push("The report has no rows.");
  if (reports.length > MAX_REPORTS) errors.push(`Too many rows (${reports.length}); the limit is ${MAX_REPORTS} per upload. Split the file.`);
  return { reports, errors };
}
