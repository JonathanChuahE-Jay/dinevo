import { useState } from "react";
import { Banner, useAction, useLoad, useSession } from "@ros/ui";

export function StaffPage() {
  const { api, can } = useSession();
  const staff = useLoad(() => api.staff(), []);
  const roles = useLoad(() => api.roles(), []);
  const branches = useLoad(() => api.branches(), []);
  const [f, setF] = useState({ name: "", email: "", password: "", role: "cashier", branch: "", code: "", pin: "" });
  const act = useAction();
  const [pinFor, setPinFor] = useState<{ id: string; pin: string } | null>(null);
  return (
    <>
      <form className="card grid" onSubmit={async (e) => {
        e.preventDefault();
        await act.run(async () => {
          await api.createStaff({ name: f.name, email: f.email, password: f.password || undefined, role: f.role, branch_id: f.branch || undefined, staff_code: f.code || undefined, pin: f.pin || undefined });
          setF({ ...f, name: "", email: "", password: "", code: "", pin: "" }); await staff.reload();
        });
      }}>
        <h3>Add staff</h3>
        <div className="form">
          <label>Name<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} required /></label>
          <label>Email<input type="email" value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} required /></label>
          <label>Password (new users)<input type="password" minLength={8} value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} /></label>
        </div>
        <div className="form">
          <label>Role<select value={f.role} onChange={(e) => setF({ ...f, role: e.target.value })}>{roles.data?.filter((r) => r.name !== "owner" || can("*")).map((r) => <option key={r.id}>{r.name}</option>)}</select></label>
          <label>Branch<select value={f.branch} onChange={(e) => setF({ ...f, branch: e.target.value })}><option value="">All branches</option>{branches.data?.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}</select></label>
          <label>Staff code (PIN login)<input value={f.code} onChange={(e) => setF({ ...f, code: e.target.value })} /></label>
          <label>PIN (4–8 digits)<input inputMode="numeric" value={f.pin} onChange={(e) => setF({ ...f, pin: e.target.value })} /></label>
        </div>
        {act.error && <Banner kind="error">{act.error}</Banner>}
        <div><button className="primary" disabled={act.busy}>Add</button></div>
      </form>
      <div className="card" style={{ overflow: "auto" }}>
        <table>
          <thead><tr><th>Name</th><th>Role</th><th>Branch</th><th>PIN login</th><th>Status</th><th /></tr></thead>
          <tbody>
            {staff.data?.map((s) => (
              <tr key={s.membership_id} style={{ opacity: s.active ? 1 : 0.5 }}>
                <td><b>{s.name}</b><div className="muted small">{s.email}</div></td><td>{s.role}</td>
                <td>{s.branch_id ? branches.data?.find((b) => b.id === s.branch_id)?.name : "All"}</td>
                <td>{s.has_pin ? `code ${s.staff_code}` : "—"}</td><td>{s.active ? <span className="tag ok">active</span> : <span className="tag">disabled</span>}</td>
                <td className="right row gap">
                  {pinFor?.id === s.membership_id ? <>
                    <input inputMode="numeric" placeholder="new PIN" value={pinFor.pin} onChange={(e) => setPinFor({ id: s.membership_id, pin: e.target.value })} style={{ width: 90 }} />
                    <button onClick={() => act.run(async () => { await api.updateStaff(s.membership_id, { pin: pinFor.pin }); setPinFor(null); await staff.reload(); })}>Set</button>
                  </> : <button onClick={() => setPinFor({ id: s.membership_id, pin: "" })}>Reset PIN</button>}
                  <button onClick={() => act.run(async () => { await api.updateStaff(s.membership_id, { active: !s.active }); await staff.reload(); })}>{s.active ? "Disable" : "Enable"}</button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
