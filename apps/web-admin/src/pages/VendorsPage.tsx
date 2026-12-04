import { useState } from "react";
import { Banner, useAction, useLoad, useSession } from "@ros/ui";
import { ConfirmDialog, DataState, StatusTag } from "../components";

interface Vendor { id: string; name: string; kind: string; contact_email: string; status: string; created_at: string }

export function VendorsPage() {
  const { api } = useSession();
  const [filter, setFilter] = useState("");
  const list = useLoad(() => api.get<Vendor[]>(`/admin/vendors?status=${encodeURIComponent(filter)}`), [filter]);
  const act = useAction();
  const [pending, setPending] = useState<{ v: Vendor; status: "approved" | "suspended" } | null>(null);

  async function confirm() {
    if (!pending) return;
    const ok = await act.run(async () => { await api.post(`/admin/vendors/${pending.v.id}/status`, { status: pending.status }); await list.reload(); return true; });
    if (ok) setPending(null);
  }
  return (
    <div className="card">
      <div className="row gap wrap"><h3 style={{ margin: 0 }}>Marketplace vendors</h3><span className="spacer" />
        <label className="row gap">Status<select value={filter} onChange={(e) => setFilter(e.target.value)}>
          <option value="">All</option><option value="pending">Pending</option><option value="approved">Approved</option><option value="suspended">Suspended</option></select></label>
        <button onClick={() => void list.reload()} disabled={list.loading}>Refresh</button></div>
      <p className="small muted">Only approved vendors' listings are visible to merchants. Suspending a vendor hides its listings.</p>
      <DataState loading={list.loading && !list.data} error={list.error} empty={list.data?.length === 0} emptyText="No vendors match this filter." onRetry={() => void list.reload()}>
        <div className="admin-scroll">
          <table><thead><tr><th>Name</th><th>Kind</th><th>Contact</th><th>Status</th><th>Registered</th><th /></tr></thead>
            <tbody>{list.data?.map((v) => (
              <tr key={v.id}><td><b>{v.name}</b></td><td>{v.kind}</td><td className="small">{v.contact_email}</td><td><StatusTag status={v.status} /></td>
                <td className="small">{new Date(v.created_at).toLocaleDateString()}</td>
                <td className="right">
                  {v.status !== "approved" && <button className="primary" onClick={() => setPending({ v, status: "approved" })}>{v.status === "pending" ? "Approve" : "Reinstate"}</button>}{" "}
                  {v.status !== "suspended" && <button className="danger" onClick={() => setPending({ v, status: "suspended" })}>Suspend</button>}
                </td></tr>
            ))}</tbody></table>
        </div>
      </DataState>
      {act.error && !pending && <Banner kind="error">{act.error}</Banner>}
      {pending && <ConfirmDialog title={`${pending.status === "approved" ? "Approve" : "Suspend"} ${pending.v.name}?`}
        message={pending.status === "approved" ? "The vendor's listings will become visible to merchants." : "The vendor's listings will be hidden from merchants."}
        confirmLabel={pending.status === "approved" ? "Approve" : "Suspend"} danger={pending.status === "suspended"}
        busy={act.busy} error={act.error} onConfirm={() => void confirm()} onCancel={() => { setPending(null); act.setError(null); }} />}
    </div>
  );
}
