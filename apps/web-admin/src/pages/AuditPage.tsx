import { useMemo, useState } from "react";
import { useLoad, useSession } from "@ros/ui";
import { DataState, downloadText, short } from "../components";
import { useMerchantNames } from "../hooks";
import { auditToCsv, filterAudit, type AuditRow } from "../lib/audit";

export function AuditPage() {
  const { api } = useSession();
  const log = useLoad(() => api.adminAudit() as Promise<AuditRow[]>, []);
  const { name, label } = useMerchantNames();
  const [action, setAction] = useState("");
  const [merchant, setMerchant] = useState("");
  const rows = useMemo(() => filterAudit(log.data ?? [], { action, merchant }, name), [log.data, action, merchant, name]);
  return (
    <div className="card">
      <div className="row gap wrap"><h3 style={{ margin: 0 }}>Platform audit log</h3><span className="spacer" />
        <label>Action<input value={action} onChange={(e) => setAction(e.target.value)} placeholder="e.g. admin.settlement" /></label>
        <label>Merchant<input value={merchant} onChange={(e) => setMerchant(e.target.value)} placeholder="name or id" /></label>
        <button onClick={() => void log.reload()} disabled={log.loading}>Refresh</button>
        <button disabled={rows.length === 0} onClick={() => downloadText(`audit-${new Date().toISOString().slice(0, 10)}.csv`, auditToCsv(rows, name))}>Export CSV ({rows.length})</button>
      </div>
      <p className="small muted">Showing the most recent entries loaded from the server (up to 200); filters and export apply to these loaded rows only.</p>
      <DataState loading={log.loading && !log.data} error={log.error} empty={log.data?.length === 0} emptyText="The audit log is empty." onRetry={() => void log.reload()}>
        {rows.length === 0 ? <p className="muted">No entries match the filters.</p> : (
          <div className="admin-scroll">
            <table><thead><tr><th>When</th><th>Action</th><th>Entity</th><th>Merchant</th></tr></thead>
              <tbody>{rows.map((e) => <tr key={e.id}><td className="small">{new Date(e.created_at).toLocaleString()}</td><td><b>{e.action}</b></td>
                <td className="small">{e.entity_type} {short(e.entity_id)}</td><td className="small">{label(e.merchant_id)}</td></tr>)}</tbody></table>
          </div>
        )}
      </DataState>
    </div>
  );
}
