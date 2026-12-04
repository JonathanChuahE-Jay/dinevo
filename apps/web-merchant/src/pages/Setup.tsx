import { useState } from "react";
import type { Branch, Station, Table } from "@ros/api-client";
import { Banner, useAction, useLoad, useSession } from "@ros/ui";

export function Setup() {
  const { api, branchId, setBranchId } = useSession();
  const branches = useLoad(() => api.branches(), []);
  const bid = branchId ?? branches.data?.[0]?.id ?? null;
  const branch = branches.data?.find((b) => b.id === bid);
  const [newName, setNewName] = useState("");
  const add = useAction();
  return (
    <>
      <div className="card grid">
        <h3>Branches</h3>
        <div className="row gap wrap">
          {branches.data?.map((b) => <button key={b.id} className={b.id === bid ? "primary" : ""} onClick={() => setBranchId(b.id)}>{b.name}{b.active ? "" : " (inactive)"}</button>)}
        </div>
        <form className="form" onSubmit={async (e) => { e.preventDefault(); await add.run(async () => { const b = await api.createBranch({ name: newName }); setNewName(""); setBranchId(b.id); await branches.reload(); }); }}>
          <label>New branch<input value={newName} onChange={(e) => setNewName(e.target.value)} required /></label>
          <button disabled={add.busy}>Add branch</button>
        </form>
        {add.error && <Banner kind={add.error.includes("limit") ? "warn" : "error"}>{add.error}</Banner>}
      </div>
      {branch && <BranchForm key={branch.id} branch={branch} onSaved={branches.reload} />}
      {branch && <FloorAndStations branchId={branch.id} />}
    </>
  );
}

function BranchForm({ branch, onSaved }: { branch: Branch; onSaved: () => void }) {
  const { api } = useSession();
  const [f, setF] = useState({ name: branch.name, address: branch.address, tax: String(branch.tax_rate_bps / 100), svc: String(branch.service_charge_bps / 100), incl: branch.tax_inclusive, label: branch.tax_label, rounding: branch.rounding_enabled, tz: branch.timezone });
  const act = useAction(); const [saved, setSaved] = useState(false);
  return (
    <form className="card grid" onSubmit={async (e) => {
      e.preventDefault(); setSaved(false);
      await act.run(async () => {
        await api.updateBranch(branch.id, { name: f.name, address: f.address, tax_rate_bps: Math.round(parseFloat(f.tax || "0") * 100), service_charge_bps: Math.round(parseFloat(f.svc || "0") * 100), tax_inclusive: f.incl, tax_label: f.label, rounding_enabled: f.rounding, timezone: f.tz });
        setSaved(true); onSaved();
      });
    }}>
      <h3>Branch settings</h3>
      <div className="form">
        <label>Name<input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} required /></label>
        <label>Address<input value={f.address} onChange={(e) => setF({ ...f, address: e.target.value })} /></label>
        <label>Timezone<input value={f.tz} onChange={(e) => setF({ ...f, tz: e.target.value })} /></label>
      </div>
      <div className="form">
        <label>Tax name<input value={f.label} onChange={(e) => setF({ ...f, label: e.target.value })} /></label>
        <label>Tax rate %<input inputMode="decimal" value={f.tax} onChange={(e) => setF({ ...f, tax: e.target.value })} /></label>
        <label>Service charge %<input inputMode="decimal" value={f.svc} onChange={(e) => setF({ ...f, svc: e.target.value })} /></label>
      </div>
      <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.incl} onChange={(e) => setF({ ...f, incl: e.target.checked })} style={{ minHeight: 0 }} /> Menu prices already include tax</label>
      <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={f.rounding} onChange={(e) => setF({ ...f, rounding: e.target.checked })} style={{ minHeight: 0 }} /> Round bill total to nearest 5 sen</label>
      {act.error && <Banner kind="error">{act.error}</Banner>}{saved && <Banner kind="ok">Saved. Tills pick up changes when they refresh the menu.</Banner>}
      <div><button className="primary" disabled={act.busy}>Save</button></div>
    </form>
  );
}

function FloorAndStations({ branchId }: { branchId: string }) {
  const { api } = useSession();
  const tables = useLoad<Table[]>(() => api.tables(branchId), [branchId]);
  const stations = useLoad<Station[]>(() => api.stations(branchId), [branchId]);
  const [t, setT] = useState({ name: "", seats: "4", area: "Main" }); const [s, setS] = useState("");
  const a1 = useAction(), a2 = useAction();
  return (
    <div className="grid" style={{ gridTemplateColumns: "repeat(auto-fit,minmax(300px,1fr))" }}>
      <div className="card grid"><h3>Tables</h3>
        <div className="chips">{tables.data?.map((x) => <span key={x.id} className="tag">{x.name} · {x.seats}</span>)}{tables.data?.length === 0 && <span className="muted">No tables yet</span>}</div>
        <form className="form" onSubmit={async (e) => { e.preventDefault(); await a1.run(async () => { await api.createTable(branchId, { name: t.name, seats: parseInt(t.seats) || 2, area: t.area }); setT({ ...t, name: "" }); await tables.reload(); }); }}>
          <label>Name<input value={t.name} onChange={(e) => setT({ ...t, name: e.target.value })} required /></label>
          <label>Seats<input type="number" min={1} value={t.seats} onChange={(e) => setT({ ...t, seats: e.target.value })} /></label>
          <label>Area<input value={t.area} onChange={(e) => setT({ ...t, area: e.target.value })} /></label>
          <button disabled={a1.busy}>Add</button>
        </form>{a1.error && <Banner kind="error">{a1.error}</Banner>}
      </div>
      <div className="card grid"><h3>Kitchen stations</h3>
        <div className="chips">{stations.data?.map((x) => <span key={x.id} className="tag">{x.name}</span>)}{stations.data?.length === 0 && <span className="muted">No stations yet — all items show on every kitchen screen</span>}</div>
        <form className="form" onSubmit={async (e) => { e.preventDefault(); await a2.run(async () => { await api.createStation(branchId, s); setS(""); await stations.reload(); }); }}>
          <label>Name<input value={s} onChange={(e) => setS(e.target.value)} required /></label><button disabled={a2.busy}>Add</button>
        </form>{a2.error && <Banner kind="error">{a2.error}</Banner>}
      </div>
    </div>
  );
}
