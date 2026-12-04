import { useMemo, useState } from "react";
import type { Station, Ticket } from "@ros/api-client";
import { Icon, Banner, LoginScreen, SessionProvider, TopBar, createApi, useInterval, useLiveEvents, useLoad, useSession } from "@ros/ui";

const api = createApi("ros.kds.tokens");

export function App() {
  return (
    <SessionProvider api={api} login={<LoginScreen api={api} title="Kitchen Display" pin onDone={() => location.reload()} />}>
      <Board />
    </SessionProvider>
  );
}

function ageClass(secs: number) { return secs > 15 * 60 ? "late" : secs > 8 * 60 ? "warn" : ""; }
function fmt(secs: number) { const m = Math.floor(secs / 60), s = secs % 60; return `${m}:${String(s).padStart(2, "0")}`; }

function Board() {
  const { api, can, branchId } = useSession();
  const [station, setStation] = useState<string>("");
  const [showReady, setShowReady] = useState(false);
  const [tick, setTick] = useState(0);
  const [err, setErr] = useState("");
  useInterval(() => setTick((t) => t + 1), 1000);

  const stations = useLoad<Station[]>(() => (branchId ? api.stations(branchId) : Promise.resolve([])), [branchId]);
  const board = useLoad<Ticket[]>(() => (branchId ? api.kds(branchId, station || undefined, showReady) : Promise.resolve([])), [branchId, station, showReady]);
  const live = useLiveEvents(() => (branchId ? api.wsUrl(branchId) : null), () => void board.reload(), [branchId]);
  // Safety net: if the socket is down, poll.
  useInterval(() => { if (!live) void board.reload(); }, 5000);

  const loadedAt = useMemo(() => Date.now(), [board.data]);
  async function act(fn: () => Promise<unknown>) {
    setErr("");
    try { await fn(); await board.reload(); } catch (e: any) { setErr(e?.message ?? "Failed"); await board.reload(); }
  }
  if (!can("kds.use")) return <div className="center"><div className="card"><p>Your role cannot use the kitchen display.</p></div></div>;

  return (
    <div className="kds kds-wrap">
      <TopBar title="Kitchen">
        <select value={station} onChange={(e) => setStation(e.target.value)} aria-label="Station">
          <option value="">All stations</option>
          {stations.data?.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
        </select>
        <label className="row gap" style={{ color: "inherit" }}><input type="checkbox" checked={showReady} onChange={(e) => setShowReady(e.target.checked)} style={{ minHeight: 0 }} /> show ready</label>
        <span className={`tag ${live ? "ok" : "warn"}`}>{live ? "live" : "reconnecting…"}</span>
      </TopBar>
      <div>
        {err && <Banner kind="error">{err}</Banner>}
        {board.error && <Banner kind="warn">{board.error}</Banner>}
        <div className="board">
          {board.data?.length === 0 && <div className="empty" style={{ width: "100%" }}><Icon name="check-check" size={36} /><span>All caught up</span></div>}
          {board.data?.map((t) => {
            const secs = t.age_seconds + Math.floor((Date.now() - loadedAt) / 1000) + 0 * tick;
            const open = t.lines.filter((l) => l.status === "pending" || l.status === "preparing");
            return (
              <div key={t.order_id} className={`ticket ${ageClass(secs)}`}>
                <div className="ticket-head">
                  <span>{t.order_no ? `#${t.order_no}` : t.local_ref}{t.table ? ` · T${t.table}` : ""} <span className="tag">{t.type.replace("_", " ")}</span></span>
                  <span className="time">{fmt(secs)}</span>
                </div>
                {t.note && <div className="k-line"><span className="note">{t.note}</span></div>}
                {t.lines.map((l) => (
                  <div key={l.id} className={`k-line ${l.status === "ready" ? "ready" : ""}`}>
                    <span><span className="q">{l.qty}×</span>{l.name}{l.variant_name ? ` (${l.variant_name})` : ""}</span>
                    {l.status === "pending" && <button onClick={() => act(() => api.setLineStatus(t.order_id, l.id, "preparing"))}>Start</button>}
                    {l.status === "preparing" && <button className="go" onClick={() => act(() => api.setLineStatus(t.order_id, l.id, "ready"))}>Ready</button>}
                    {l.status === "ready" && <button onClick={() => act(() => api.setLineStatus(t.order_id, l.id, "preparing"))}>Recall</button>}
                    {l.modifiers?.length > 0 && <span className="mods">{l.modifiers.map((m) => m.name).join(" · ")}</span>}
                    {l.note && <span className="note"><Icon name="alert-triangle" size={16} /> {l.note}</span>}
                  </div>
                ))}
                {open.length > 0 && (
                  <div className="ticket-foot"><button onClick={() => act(async () => { for (const l of open) await api.setLineStatus(t.order_id, l.id, "ready"); })}>Bump all</button></div>
                )}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
