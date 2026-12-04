import { toCsv } from "./csv";

export interface AuditRow { id: number; action: string; entity_type: string; entity_id: string; created_at: string; actor_user_id?: string | null; merchant_id?: string | null }
export interface AuditFilter { action: string; merchant: string }

/** Client-side filter: action substring (case-insensitive); merchant matches id prefix/substring or the merchant's name. */
export function filterAudit(rows: AuditRow[], f: AuditFilter, merchantName: (id: string) => string | undefined = () => undefined): AuditRow[] {
  const a = f.action.trim().toLowerCase();
  const m = f.merchant.trim().toLowerCase();
  return rows.filter((r) => {
    if (a && !r.action.toLowerCase().includes(a)) return false;
    if (m) {
      const id = (r.merchant_id ?? "").toLowerCase();
      const name = (r.merchant_id ? merchantName(r.merchant_id) ?? "" : "").toLowerCase();
      if (!id.includes(m) && !name.includes(m)) return false;
    }
    return true;
  });
}

export function auditToCsv(rows: AuditRow[], merchantName: (id: string) => string | undefined = () => undefined): string {
  return toCsv(
    ["id", "created_at", "action", "entity_type", "entity_id", "merchant_id", "merchant_name", "actor_user_id"],
    rows.map((r) => [r.id, r.created_at, r.action, r.entity_type, r.entity_id, r.merchant_id ?? "", r.merchant_id ? merchantName(r.merchant_id) ?? "" : "", r.actor_user_id ?? ""]),
  );
}
