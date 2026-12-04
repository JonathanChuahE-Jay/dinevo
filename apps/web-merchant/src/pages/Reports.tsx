import { useState } from "react";
import { daysAgo, formatMoney, today } from "@ros/api-client";
import { Banner, useAction, useLoad, useSession } from "@ros/ui";

export function ReportsPage() {
  const { api, branchId, me } = useSession();
  const [from, setFrom] = useState(daysAgo(29));
  const [to, setTo] = useState(today());
  const [all, setAll] = useState(!me?.branch_id);
  const q = { from, to, ...(all ? {} : { branch_id: branchId ?? "" }) };
  const sales = useLoad(() => api.sales(q), [from, to, all, branchId]);
  const top = useLoad(() => api.topItems(q), [from, to, all, branchId]);
  const act = useAction();
  const rows = sales.data ?? [];
  const sum = (k: "total_cents" | "net_cents" | "tax_cents" | "refunded_cents" | "discount_cents") => rows.reduce((a, r) => a + r[k], 0);
  const max = Math.max(1, ...rows.map((r) => r.net_cents));
  return (
    <>
      <div className="card form">
        <label>From<input type="date" value={from} onChange={(e) => setFrom(e.target.value)} /></label>
        <label>To<input type="date" value={to} onChange={(e) => setTo(e.target.value)} /></label>
        {!me?.branch_id && <label className="row gap" style={{ flexDirection: "row" }}><input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} style={{ minHeight: 0 }} /> All branches</label>}
        <span className="spacer" />
        <button onClick={() => act.run(() => api.downloadCsv("sales", q))}>Export sales CSV</button>
        <button onClick={() => act.run(() => api.downloadCsv("ledger", q))}>Export ledger CSV</button>
      </div>
      {act.error && <Banner kind="error">{act.error}</Banner>}
      <div className="grid" style={{ gridTemplateColumns: "repeat(auto-fit,minmax(150px,1fr))" }}>
        <div className="card stat"><span className="muted">Net sales</span><b>{formatMoney(sum("net_cents"))}</b></div>
        <div className="card stat"><span className="muted">Billed total</span><b>{formatMoney(sum("total_cents"))}</b></div>
        <div className="card stat"><span className="muted">Tax collected</span><b>{formatMoney(sum("tax_cents"))}</b></div>
        <div className="card stat"><span className="muted">Discounts</span><b>{formatMoney(sum("discount_cents"))}</b></div>
        <div className="card stat"><span className="muted">Refunds</span><b>{formatMoney(sum("refunded_cents"))}</b></div>
        <div className="card stat"><span className="muted">Orders</span><b>{rows.reduce((a, r) => a + r.orders, 0)}</b></div>
      </div>
      <div className="card grid"><h3>Daily net sales</h3>
        <div className="bars">{rows.map((r) => <div key={r.day} className="row gap"><span className="small" style={{ width: 90 }}>{r.day}</span><div className="bar" style={{ width: `${(r.net_cents / max) * 70}%` }} /><span className="small">{formatMoney(r.net_cents)}</span></div>)}</div>
        {rows.length === 0 && <p className="muted">No sales in this period.</p>}
      </div>
      <div className="card"><h3>Top items</h3>
        <table><thead><tr><th>Item</th><th className="num">Qty</th><th className="num">Revenue</th></tr></thead>
          <tbody>{top.data?.map((t) => <tr key={t.name}><td>{t.name}</td><td className="num">{t.qty}</td><td className="num">{formatMoney(t.revenue_cents)}</td></tr>)}</tbody></table>
      </div>
    </>
  );
}
