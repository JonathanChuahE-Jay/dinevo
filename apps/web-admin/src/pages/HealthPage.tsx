import { useEffect, useState } from "react";
import { Banner, useInterval, useLoad, useSession } from "@ros/ui";
import { DataState } from "../components";
import { ageLabel, DEGRADED_NOTIFICATION_AGE_MINUTES, isNotificationBacklogStale } from "../lib/health";

interface Health {
  time: string; status: "ok" | "degraded" | string;
  queues: { notifications_pending: number; notifications_failed_24h: number; oldest_pending_notification: string | null; webhooks_pending: number; webhooks_failed_24h: number; einvoices_awaiting_submission: number };
  platform: { merchants: number; active_merchants: number; orders_24h: number; open_support_cases: number; database_size: string };
}

function Stat({ label, value, warn }: { label: string; value: string | number; warn?: boolean }) {
  return <div className="admin-stat" style={warn ? { borderColor: "#fde68a", background: "#fffbeb" } : undefined}><span className="small muted">{label}</span><b>{value}</b></div>;
}

export function HealthPage() {
  const { api } = useSession();
  const h = useLoad(() => api.get<Health>("/admin/health"), []);
  const [now, setNow] = useState(Date.now());
  useInterval(() => { void h.reload(); setNow(Date.now()); }, 15000);
  useEffect(() => { if (h.data) setNow(Date.now()); }, [h.data]);
  const d = h.data;
  const q = d?.queues, p = d?.platform;
  return (
    <div className="card grid">
      <div className="row gap wrap"><h3 style={{ margin: 0 }}>System health</h3>
        {d && <span className={`tag big ${d.status === "ok" ? "ok" : "err"}`}>{d.status}</span>}
        <span className="spacer" />
        <span className="small muted">{d ? `Updated ${new Date(d.time).toLocaleTimeString()} · ` : ""}auto-refresh every 15s</span>
        <button onClick={() => void h.reload()} disabled={h.loading}>Refresh now</button></div>
      {h.error && d && <Banner kind="warn">Refresh failed ({h.error}); showing the last successful reading.</Banner>}
      <DataState loading={h.loading && !d} error={d ? null : h.error} onRetry={() => void h.reload()}>
        {d && q && p && (<>
          {d.status !== "ok" && <Banner kind="error"><b>Degraded.</b> At least one background queue needs attention — see the highlighted counters below.</Banner>}
          <h4 style={{ margin: 0 }}>Queues</h4>
          <div className="admin-stats">
            <Stat label="Notifications pending" value={q.notifications_pending} />
            <Stat label="Notifications failed (24h)" value={q.notifications_failed_24h} warn={q.notifications_failed_24h > 0} />
            <Stat label="Oldest pending notification" value={ageLabel(q.oldest_pending_notification, now)} warn={isNotificationBacklogStale(q.oldest_pending_notification, now)} />
            <Stat label="Webhooks pending" value={q.webhooks_pending} />
            <Stat label="Webhooks failed (24h)" value={q.webhooks_failed_24h} warn={q.webhooks_failed_24h > 0} />
            <Stat label="E-invoices awaiting submission" value={q.einvoices_awaiting_submission} />
          </div>
          <h4 style={{ margin: 0 }}>Platform</h4>
          <div className="admin-stats">
            <Stat label="Merchants" value={p.merchants} /><Stat label="Active merchants" value={p.active_merchants} />
            <Stat label="Orders (24h)" value={p.orders_24h} /><Stat label="Open support cases" value={p.open_support_cases} />
            <Stat label="Database size" value={p.database_size} />
          </div>
        </>)}
      </DataState>
      <Banner kind="info"><b>What does “degraded” mean?</b> Status is <b>ok</b> unless (a) any notification failed in the last 24 hours, (b) any webhook delivery failed in the last 24 hours, or (c) the oldest pending notification has been waiting more than {DEGRADED_NOTIFICATION_AGE_MINUTES} minutes (the sender is stuck or behind). Degraded does not mean orders or payments are failing — it means customer notifications or merchant webhooks are not being delivered reliably. Pending e-invoices and open support cases are shown for information and do not affect the status.</Banner>
    </div>
  );
}
