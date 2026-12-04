import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { LoginScreen, SessionProvider, TopBar, createApi, useSession } from "@ros/ui";
import { PosStore } from "./store";
import { Pos } from "./Pos";

const api = createApi("ros.pos.tokens");

export function App() {
  return (
    <SessionProvider api={api} login={<LoginScreen api={api} title="Restaurant POS" pin onDone={() => location.reload()} />}>
      <Shell />
    </SessionProvider>
  );
}

function Shell() {
  const { me, api, branchId, setBranchId, can } = useSession();
  const [noBranch, setNoBranch] = useState(false);
  // Users who can work in every branch have no fixed branch: pick the first (or remembered) one.
  useEffect(() => {
    if (branchId) return;
    api.branches().then((b) => { if (b[0]) setBranchId(b[0].id); else setNoBranch(true); }).catch(() => setNoBranch(true));
  }, [branchId, api, setBranchId]);
  if (!can("order.create")) return <div className="center"><div className="card"><TopBar title="POS" /><p>Your role cannot use the POS.</p></div></div>;
  if (!branchId) return <div className="center muted">{noBranch ? "No branch available. Ask a manager to set one up." : "Loading…"}</div>;
  return <Ready key={`${me?.active_membership_id}:${branchId}`} branchId={branchId} />;
}

function Ready({ branchId }: { branchId: string }) {
  const store = useMemo(() => new PosStore(api), []);
  const [started, setStarted] = useState(false);
  useMemo(() => { void store.start(branchId).finally(() => setStarted(true)); return null; }, [store, branchId]);
  const snap = useSyncExternalStore(store.subscribe, store.getSnapshot);
  if (!started && !snap.menu) return <div className="center muted">Loading menu…</div>;
  return <Pos store={store} snap={snap} branchId={branchId} />;
}
