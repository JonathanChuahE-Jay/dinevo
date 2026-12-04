import { useState } from "react";
import { formatMoney } from "@ros/api-client";
import { Banner, useSession } from "@ros/ui";
import { Card, Load, Page, Status, Tag, useApi, useSubmit } from "../../components/kit";
import { AI_ERRORS } from "../../lib/errors";
import { barLayout, formatMetric, mapeQuality, summarize, type Metric } from "../../lib/chart";
import { CLASS_INFO, classCounts, classInfo, sortProfit, toolLabel, type ProfitRow, type ProfitSort } from "../../lib/misc";
import { weekdayShort } from "../../lib/format";
import { ok, fail } from "../../lib/result";

export function InsightsPage() {
  return (
    <Page title="Insights" intro="Worked out from your own sales, recipes and stock. Needs the AI & insights add-on.">
      <Ask /><Forecast /><Profit /><Ingredients /><Waste />
    </Page>
  );
}

function Ask() {
  const { api } = useSession();
  const [q, setQ] = useState("");
  const s = useSubmit(AI_ERRORS);
  const [r, setR] = useState<any>(null);
  return (
    <Card title="Ask your data">
      <form className="row gap" onSubmit={(e) => { e.preventDefault(); void s.submit(q.trim() ? ok(q.trim()) : fail("Type a question first."), (x) => api.post("/insights/ask", { question: x }), "", setR); }}>
        <input style={{ flex: 1 }} value={q} onChange={(e) => setQ(e.target.value)} placeholder="e.g. What are my best sellers? Which ingredients are running low?" aria-label="Question" /><button className="primary" disabled={s.busy}>Ask</button>
      </form>
      <div className="chips">{["What are my best sellers?", "How are sales this week?", "What is running low?", "What is my forecast?"].map((x) => <button key={x} type="button" className="small" onClick={() => setQ(x)}>{x}</button>)}</div>
      <Status error={s.error} />
      {r && <Banner kind="info"><div>{r.answer}</div>{(r.tools_used ?? []).length > 0 && <div className="muted small" style={{ marginTop: ".3rem" }}>Based on: {r.tools_used.map(toolLabel).join(", ")}. Only your restaurant's data was used.</div>}</Banner>}
    </Card>
  );
}

function Forecast() {
  const { api } = useSession();
  const [metric, setMetric] = useState<Metric>("sales_cents");
  const q = useApi(() => api.get<any>(`/insights/forecast?metric=${metric}`), [metric]);
  return (
    <Card title="Next 7 days" actions={<select value={metric} onChange={(e) => setMetric(e.target.value as Metric)}><option value="sales_cents">Sales</option><option value="orders">Orders</option></select>}>
      <Load q={q}>{(d) => {
        if (d.method === "insufficient_data") return <p className="muted">{d.message}</p>;
        const pts: { day: string; value: number }[] = d.forecast ?? [];
        const W = 560, H = 180, bars = barLayout(pts.map((p) => p.value), pts.map((p) => weekdayShort(p.day)), W, H).bars;
        const sum = summarize(pts.map((p) => p.value)); const mq = mapeQuality(d.backtest_mape_pct);
        return <>
          <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Forecast bar chart" style={{ width: "100%", maxWidth: 640 }}>{bars.map((b, i) => <g key={i}><rect x={b.x} y={b.y} width={b.w} height={b.h} fill="#93c5fd"><title>{b.label}: {formatMetric(metric, b.value)}</title></rect><text x={b.x + b.w / 2} y={H - 6} fontSize="11" textAnchor="middle">{b.label}</text></g>)}</svg>
          <div className="row gap wrap"><span>Total <b>{formatMetric(metric, sum.total)}</b></span><span>Average/day <b>{formatMetric(metric, sum.mean)}</b></span><Tag kind={mq.kind}>{mq.label}</Tag><span className="muted small">Typical error on the last 2 weeks: {d.backtest_mape_pct}%</span></div>
          <p className="muted small">A weekday-seasonal estimate. Treat it as a guide: holidays, weather and promotions are not included.</p></>;
      }}</Load>
    </Card>
  );
}

function Profit() {
  const { api } = useSession();
  const q = useApi(() => api.get<ProfitRow[]>("/insights/profitability"), []);
  const [by, setBy] = useState<ProfitSort>("profit");
  return (
    <Card title="Dish profitability" actions={<select value={by} onChange={(e) => setBy(e.target.value as ProfitSort)}><option value="profit">By profit (28d)</option><option value="margin">By margin</option><option value="sold">By sold</option><option value="name">By name</option></select>}>
      <Load q={q} empty={<p className="muted">No dishes yet.</p>}>{(rows) => { const c = classCounts(rows); return <>
        <div className="row gap wrap">{(Object.keys(CLASS_INFO) as (keyof typeof CLASS_INFO)[]).map((k) => <Tag key={k} kind={CLASS_INFO[k].kind}>{CLASS_INFO[k].label}: {c[k]}</Tag>)}</div>
        <table><thead><tr><th>Dish</th><th className="num">Price</th><th className="num">Cost</th><th className="num">Margin</th><th className="num">Sold 28d</th><th>Class</th></tr></thead><tbody>{sortProfit(rows, by).map((r) => { const ci = classInfo(r.class); return (
          <tr key={r.item_id}><td><b>{r.name}</b></td><td className="num">{formatMoney(r.price_cents)}</td><td className="num">{r.has_recipe ? formatMoney(Math.round(r.recipe_cost_cents)) : "—"}</td><td className="num">{r.margin_pct != null ? `${r.margin_pct}%` : "—"}</td><td className="num">{r.sold_28d}</td><td title={ci.advice}><Tag kind={ci.kind}>{ci.label}</Tag></td></tr>); })}</tbody></table>
        <p className="muted small">Star = popular & profitable · Workhorse = popular, thin margin · Puzzle = profitable, slow · Dog = neither. Cost comes from the recipes you enter under Inventory.</p></>; }}</Load>
    </Card>
  );
}

function Ingredients() {
  const { api, branchId } = useSession();
  const q = useApi(() => api.get<any[]>(`/insights/ingredients${branchId ? `?branch_id=${branchId}` : ""}`), [branchId]);
  return (
    <Card title="Ingredient needs"><Load q={q} empty={<p className="muted">Add ingredients and recipes under Inventory to see needs.</p>}>{(rows) => <table><thead><tr><th>Ingredient</th><th className="num">In stock</th><th className="num">Daily use</th><th className="num">Days left</th><th className="num">Need 7d</th><th className="num">Suggested order</th><th /></tr></thead><tbody>{rows.map((r) => (
      <tr key={r.ingredient_id}><td>{r.name}</td><td className="num">{r.stock} {r.unit}</td><td className="num">{r.avg_daily_use}</td><td className="num">{r.days_of_cover ?? "—"}</td><td className="num">{r.need_next_7_days}</td><td className="num">{r.suggested_order_qty || "—"}</td><td>{r.status !== "ok" && <Tag kind="err">{r.status.replace("_", " ")}</Tag>}</td></tr>))}</tbody></table>}</Load></Card>
  );
}

function Waste() {
  const { api, branchId } = useSession();
  const q = useApi(() => api.get<any>(`/insights/waste${branchId ? `?branch_id=${branchId}` : ""}`), [branchId]);
  return (
    <Card title="Waste (last 28 days)"><Load q={q}>{(d) => <>
      <div className="row gap wrap"><span>Recorded wastage <b>{formatMoney(d.wastage_cost_cents ?? 0)}</b></span><span>Voided orders <b>{formatMoney(d.voided_order_value_cents ?? 0)}</b></span></div>
      {(d.wastage ?? []).length === 0 ? <p className="muted">No wastage recorded. Log wastage under Inventory to track it.</p> : <table><thead><tr><th>Ingredient</th><th className="num">Qty</th><th className="num">Cost</th></tr></thead><tbody>{d.wastage.map((w: any) => <tr key={w.ingredient}><td>{w.ingredient}</td><td className="num">{w.qty_wasted} {w.unit}</td><td className="num">{formatMoney(w.cost_cents)}</td></tr>)}</tbody></table>}</>}</Load></Card>
  );
}
