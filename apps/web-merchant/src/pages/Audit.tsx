import { useLoad, useSession } from "@ros/ui";

export function AuditPage() {
  const { api } = useSession();
  const log = useLoad(() => api.audit(), []);
  return (
    <div className="card" style={{ overflow: "auto" }}>
      <h3>Audit log</h3>
      <p className="muted small">Every refund, void, discount, menu and staff change is recorded here and cannot be edited or deleted.</p>
      <table><thead><tr><th>When</th><th>Action</th><th>Entity</th><th>Details</th></tr></thead>
        <tbody>{log.data?.map((e: any) => <tr key={e.id}><td className="small">{new Date(e.created_at).toLocaleString()}</td><td><b>{e.action}</b></td><td className="small">{e.entity_type} {String(e.entity_id).slice(0, 8)}</td>
          <td className="small muted">{e.meta && Object.keys(e.meta).length ? JSON.stringify(e.meta) : ""}</td></tr>)}</tbody></table>
    </div>
  );
}
