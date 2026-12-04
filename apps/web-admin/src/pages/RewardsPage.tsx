import { useEffect, useState } from "react";
import { Banner, useAction, useLoad, useSession } from "@ros/ui";
import { formatMoney } from "@ros/api-client";
import { ConfirmDialog, DataState } from "../components";
import { useMerchantNames } from "../hooks";
import { rewardPaybackPercent, validateRewardRule } from "../lib/rewards";

interface RewardsData { settings: { points_per_rm: number; point_value_cents: number }; unsettled: { issuer: string; redeemer: string; unsettled_cents: number }[] | null }

export function RewardsPage() {
  const { api } = useSession();
  const { label } = useMerchantNames();
  const data = useLoad(() => api.get<RewardsData>("/admin/rewards"), []);
  const [ppr, setPpr] = useState(""); const [pv, setPv] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [saved, setSaved] = useState(false);
  const act = useAction();
  useEffect(() => { if (data.data) { setPpr(String(data.data.settings.points_per_rm)); setPv(String(data.data.settings.point_value_cents)); } }, [data.data]);

  const nPpr = ppr.trim() === "" ? NaN : Number(ppr), nPv = pv.trim() === "" ? NaN : Number(pv);
  const err = validateRewardRule(nPpr, nPv);
  const unsettled = data.data?.unsettled ?? [];
  const total = unsettled.reduce((s, u) => s + u.unsettled_cents, 0);

  async function save() {
    const ok = await act.run(async () => { await api.put("/admin/rewards", { points_per_rm: nPpr, point_value_cents: nPv }); await data.reload(); return true; });
    if (ok) { setConfirm(false); setSaved(true); }
  }
  return (
    <>
      <div className="card grid">
        <h3 style={{ margin: 0 }}>Platform rewards rule</h3>
        <p className="small muted" style={{ margin: 0 }}>Customers earn <b>points per RM</b> spent; each point is worth <b>point value</b> cents when redeemed at any merchant. The platform must never create value: points per RM × point value must be at most 100 cents (100% of the RM spent).</p>
        <DataState loading={data.loading && !data.data} error={data.error} onRetry={() => void data.reload()}>
          <div className="admin-form">
            <label>Points per RM<input inputMode="decimal" value={ppr} onChange={(e) => { setPpr(e.target.value); setSaved(false); }} /></label>
            <label>Point value (cents)<input inputMode="decimal" value={pv} onChange={(e) => { setPv(e.target.value); setSaved(false); }} /></label>
            <div><button className="primary" disabled={!!err || act.busy} onClick={() => setConfirm(true)}>Save rule…</button></div>
          </div>
          {err ? <Banner kind="warn">{err}</Banner> : <p className="small muted" style={{ margin: 0 }}>Effective reward: {rewardPaybackPercent(nPpr, nPv).toFixed(2).replace(/\.?0+$/, "")}% of spend returned as points.</p>}
          {saved && <Banner kind="ok">Rewards rule saved.</Banner>}
          {act.error && !confirm && <Banner kind="error">{act.error}</Banner>}
        </DataState>
        {confirm && <ConfirmDialog title="Change rewards rule?" message={<>Customers will earn {nPpr} point(s) per RM, each worth {nPv} cent(s). This applies to future earnings.</>} confirmLabel="Save rule"
          busy={act.busy} error={act.error} onConfirm={() => void save()} onCancel={() => { setConfirm(false); act.setError(null); }} />}
      </div>
      <div className="card">
        <div className="row gap wrap"><h3 style={{ margin: 0 }}>Unsettled cross-merchant liabilities</h3><span className="spacer" /><button onClick={() => void data.reload()} disabled={data.loading}>Refresh</button></div>
        <p className="small muted">When a customer redeems points at a merchant that did not issue them, the issuer owes the redeeming merchant. These amounts are netted into settlements when settlements are run.</p>
        <DataState loading={data.loading && !data.data} error={data.error} empty={unsettled.length === 0} emptyText="No unsettled reward liabilities." onRetry={() => void data.reload()}>
          <div className="admin-scroll"><table><thead><tr><th>Issuer (owes)</th><th>Redeemer (is owed)</th><th className="num">Unsettled</th></tr></thead>
            <tbody>{unsettled.map((u) => <tr key={`${u.issuer}-${u.redeemer}`}><td>{label(u.issuer)}</td><td>{label(u.redeemer)}</td><td className="num">{formatMoney(u.unsettled_cents)}</td></tr>)}</tbody>
            <tfoot><tr><td colSpan={2}>Total</td><td className="num">{formatMoney(total)}</td></tr></tfoot></table></div>
        </DataState>
      </div>
    </>
  );
}
