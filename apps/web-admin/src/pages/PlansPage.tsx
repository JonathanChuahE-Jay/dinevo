import { useLoad, useSession } from "@ros/ui";
import { formatMoney } from "@ros/api-client";
import { DataState } from "../components";
import { formatBps } from "../lib/merchant";

interface Plan { code: string; name: string; monthly_price_cents: number; max_branches: number; modules: string[]; max_staff?: number | null; commission_bps?: number | null }

export function PlansPage() {
  const { api } = useSession();
  const plans = useLoad(() => api.get<Plan[]>("/admin/plans"), []);
  return (
    <div className="card">
      <h3>Plans</h3>
      <DataState loading={plans.loading && !plans.data} error={plans.error} empty={plans.data?.length === 0} emptyText="No plans defined." onRetry={() => void plans.reload()}>
        <div className="admin-scroll">
          <table><thead><tr><th>Plan</th><th className="num">Monthly</th><th className="num">Branches</th><th className="num">Staff</th><th className="num">Commission</th><th>Modules</th></tr></thead>
            <tbody>{plans.data?.map((p) => (
              <tr key={p.code}><td><b>{p.name}</b> <span className="small muted">{p.code}</span></td>
                <td className="num">{formatMoney(p.monthly_price_cents)}</td><td className="num">{p.max_branches}</td>
                <td className="num">{p.max_staff ?? "—"}</td><td className="num">{formatBps(p.commission_bps)}</td>
                <td>{(p.modules ?? []).join(", ")}</td></tr>
            ))}</tbody></table>
        </div>
      </DataState>
    </div>
  );
}
