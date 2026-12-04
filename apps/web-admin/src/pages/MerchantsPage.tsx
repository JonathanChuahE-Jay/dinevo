import { useState } from "react";
import { Banner, useAction, useLoad, useSession } from "@ros/ui";
import { formatMoney } from "@ros/api-client";
import type { AdminMerchant } from "@ros/api-client";
import { ConfirmDialog, DataState, Drawer, StatusTag } from "../components";
import { formatBps, parseCommissionOverride } from "../lib/merchant";

interface Addon { code: string; name: string; monthly_price_cents: number; modules: string[] }
type Pending = { merchant: AdminMerchant; status: "active" | "suspended" } | null;

export function MerchantsPage() {
  const { api } = useSession();
  const [filter, setFilter] = useState("");
  const [pending, setPending] = useState<Pending>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const list = useLoad(() => api.adminMerchants(filter), [filter]);
  const plans = useLoad(() => api.adminPlans(), []);
  const act = useAction();
  const statusAct = useAction();
  const selected = list.data?.find((m) => m.id === selectedId) ?? null;

  async function confirmStatus(reason: string) {
    if (!pending) return;
    const ok = await statusAct.run(async () => { await api.adminSetStatus(pending.merchant.id, pending.status, reason); await list.reload(); return true; });
    if (ok) setPending(null);
  }

  return (
    <div className="card">
      <div className="row gap wrap"><h3 style={{ margin: 0 }}>Merchants</h3><span className="spacer" />
        <label className="row gap">Status
          <select value={filter} onChange={(e) => setFilter(e.target.value)}>
            <option value="">All</option><option value="pending">Pending approval</option><option value="active">Active</option><option value="suspended">Suspended</option>
          </select></label>
        <button onClick={() => void list.reload()} disabled={list.loading}>Refresh</button></div>
      {act.error && <Banner kind="error">{act.error}</Banner>}
      <DataState loading={list.loading && !list.data} error={list.error} empty={list.data?.length === 0} emptyText="No merchants match this filter." onRetry={() => void list.reload()}>
        <div className="admin-scroll">
          <table><thead><tr><th>Name</th><th>Code</th><th>Status</th><th>Plan</th><th className="num">Branches</th><th>Created</th><th /></tr></thead>
            <tbody>{list.data?.map((m) => (
              <tr key={m.id}><td><b>{m.name}</b></td><td className="small">{m.slug}</td>
                <td><StatusTag status={m.status} /></td>
                <td><select value={m.plan_code} disabled={act.busy} aria-label={`Plan for ${m.name}`}
                  onChange={(e) => void act.run(async () => { await api.adminSetPlan(m.id, e.target.value); await list.reload(); })}>
                  {!plans.data?.some((p) => p.code === m.plan_code) && <option value={m.plan_code}>{m.plan_code}</option>}
                  {plans.data?.map((p) => <option key={p.code} value={p.code}>{p.name}</option>)}</select></td>
                <td className="num">{m.branches}</td><td className="small">{new Date(m.created_at).toLocaleDateString()}</td>
                <td className="right"><div className="row gap wrap" style={{ justifyContent: "flex-end" }}>
                  <button onClick={() => setSelectedId(m.id)}>Manage</button>
                  {m.status !== "active" && <button className="primary" disabled={act.busy} onClick={() => setPending({ merchant: m, status: "active" })}>{m.status === "pending" ? "Approve" : "Reactivate"}</button>}
                  {m.status === "active" && <button className="danger" disabled={act.busy} onClick={() => setPending({ merchant: m, status: "suspended" })}>Suspend</button>}
                </div></td></tr>
            ))}</tbody></table>
        </div>
      </DataState>
      {pending && (
        <ConfirmDialog
          title={pending.status === "suspended" ? `Suspend ${pending.merchant.name}?` : `${pending.merchant.status === "pending" ? "Approve" : "Reactivate"} ${pending.merchant.name}?`}
          message={pending.status === "suspended" ? "Staff of this merchant will lose access until it is reactivated." : "The merchant will be able to log in and trade."}
          confirmLabel={pending.status === "suspended" ? "Suspend" : "Confirm"} danger={pending.status === "suspended"}
          reasonLabel={pending.status === "suspended" ? "Reason for suspension (required)" : undefined}
          busy={statusAct.busy} error={statusAct.error}
          onConfirm={(r) => void confirmStatus(r)} onCancel={() => { setPending(null); statusAct.setError(null); }} />
      )}
      {selected && <MerchantDrawer merchant={selected} onClose={() => setSelectedId(null)} />}
    </div>
  );
}

function MerchantDrawer({ merchant, onClose }: { merchant: AdminMerchant; onClose: () => void }) {
  const { api } = useSession();
  const addons = useLoad(() => api.get<Addon[]>("/admin/addons"), []);
  // The API does not report each merchant's current add-ons / override / deployment mode,
  // so we only display what was applied during this session.
  const [applied, setApplied] = useState<Record<string, boolean>>({});
  const [commission, setCommission] = useState("");
  const [appliedCommission, setAppliedCommission] = useState<number | null | undefined>(undefined);
  const [mode, setMode] = useState<"shared" | "dedicated" | "white_label">("shared");
  const [appliedMode, setAppliedMode] = useState<string | null>(null);
  const [confirmMode, setConfirmMode] = useState(false);
  const [notice, setNotice] = useState("");
  const addonAct = useAction(); const commAct = useAction(); const modeAct = useAction();
  const parsed = parseCommissionOverride(commission);

  async function toggleAddon(a: Addon, active: boolean) {
    await addonAct.run(async () => {
      await api.post(`/admin/merchants/${merchant.id}/addons`, { code: a.code, active });
      setApplied((s) => ({ ...s, [a.code]: active })); setNotice(`${a.name} ${active ? "enabled" : "disabled"}.`);
    });
  }
  async function saveCommission() {
    if (!parsed.ok) return;
    await commAct.run(async () => {
      await api.post(`/admin/merchants/${merchant.id}/commission`, { commission_bps: parsed.bps });
      setAppliedCommission(parsed.bps); setNotice(parsed.bps === null ? "Commission override cleared (plan rate applies)." : `Commission override set to ${formatBps(parsed.bps)}.`);
    });
  }
  async function saveMode() {
    const ok = await modeAct.run(async () => {
      await api.post(`/admin/merchants/${merchant.id}/deployment`, { mode });
      setAppliedMode(mode); setNotice(`Deployment mode recorded as ${mode}.`); return true;
    });
    if (ok) setConfirmMode(false);
  }

  return (
    <Drawer title={merchant.name} onClose={onClose}>
      <div className="row gap wrap"><StatusTag status={merchant.status} /><span className="small muted">{merchant.slug} · plan {merchant.plan_code} · {merchant.branches} branch(es)</span></div>
      {notice && <Banner kind="ok">{notice}</Banner>}
      <Banner kind="info">The API does not report a merchant's current add-ons, commission override or deployment mode; the controls below show only changes applied in this session.</Banner>

      <section>
        <h4 style={{ margin: 0 }}>Add-ons</h4>
        {addonAct.error && <Banner kind="error">{addonAct.error}</Banner>}
        <DataState loading={addons.loading} error={addons.error} empty={addons.data?.length === 0} emptyText="No add-ons are defined." onRetry={() => void addons.reload()}>
          {addons.data?.map((a) => (
            <div key={a.code} className="row gap wrap">
              <div style={{ flex: 1, minWidth: 160 }}><b>{a.name}</b> <span className="small muted">{formatMoney(a.monthly_price_cents)}/mo</span>
                <div className="small muted">{a.modules.join(", ")}</div></div>
              {applied[a.code] !== undefined && <span className={`tag ${applied[a.code] ? "ok" : ""}`}>{applied[a.code] ? "enabled" : "disabled"}</span>}
              <button disabled={addonAct.busy} onClick={() => void toggleAddon(a, true)}>Enable</button>
              <button disabled={addonAct.busy} onClick={() => void toggleAddon(a, false)}>Disable</button>
            </div>
          ))}
        </DataState>
      </section>

      <section>
        <h4 style={{ margin: 0 }}>Commission override</h4>
        <p className="small muted" style={{ margin: 0 }}>Percent of online sales, 0–30%. Leave empty to remove the override and use the plan rate.{appliedCommission !== undefined && ` Last applied: ${appliedCommission === null ? "plan rate" : formatBps(appliedCommission)}.`}</p>
        <div className="row gap wrap">
          <label>Commission %<input inputMode="decimal" value={commission} onChange={(e) => setCommission(e.target.value)} placeholder="plan rate" /></label>
          <button className="primary" disabled={commAct.busy || !parsed.ok} onClick={() => void saveCommission()}>{commAct.busy ? "Saving…" : "Save"}</button>
        </div>
        {!parsed.ok && <Banner kind="warn">{parsed.error}</Banner>}
        {commAct.error && <Banner kind="error">{commAct.error}</Banner>}
      </section>

      <section>
        <h4 style={{ margin: 0 }}>Deployment mode</h4>
        <p className="small muted" style={{ margin: 0 }}>Recorded property used for billing; changing it does not move any data.{appliedMode && ` Last applied: ${appliedMode}.`}</p>
        <div className="row gap wrap">
          <label>Mode<select value={mode} onChange={(e) => setMode(e.target.value as typeof mode)}><option value="shared">shared</option><option value="dedicated">dedicated</option><option value="white_label">white_label</option></select></label>
          <button disabled={modeAct.busy} onClick={() => setConfirmMode(true)}>Apply…</button>
        </div>
      </section>
      {confirmMode && <ConfirmDialog title="Change deployment mode?" message={<>Set <b>{merchant.name}</b> to <b>{mode}</b>? This affects billing.</>} confirmLabel="Apply"
        busy={modeAct.busy} error={modeAct.error} onConfirm={() => void saveMode()} onCancel={() => { setConfirmMode(false); modeAct.setError(null); }} />}
    </Drawer>
  );
}
