import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage, isUnauthorized } from "./errors";
import { useAuth } from "./auth";

export interface Query<T> {
  data: T | null;
  error: string | null;
  loading: boolean;
  /** The query needs a signed-in customer and there is none. */
  needsLogin: boolean;
  reload: () => Promise<void>;
  setData: (d: T | null) => void;
}

/** Loads data when deps change. `auth` queries wait for a signed-in customer. */
export function useQuery<T>(fn: () => Promise<T>, deps: unknown[], opts: { auth?: boolean; enabled?: boolean } = {}): Query<T> {
  const { user, ready, setUser } = useAuth();
  const enabled = opts.enabled !== false;
  const blocked = !!opts.auth && ready && !user;
  const waiting = !!opts.auth && !ready;
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const fnRef = useRef(fn); fnRef.current = fn;
  const seq = useRef(0);

  const reload = useCallback(async () => {
    const my = ++seq.current;
    try {
      const d = await fnRef.current();
      if (my === seq.current) { setData(d); setError(null); }
    } catch (e) {
      if (my !== seq.current) return;
      if (opts.auth && isUnauthorized(e)) setUser(null);
      setError(errorMessage(e));
    } finally { if (my === seq.current) setLoading(false); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [opts.auth, setUser]);

  useEffect(() => {
    if (!enabled || blocked || waiting) { seq.current++; setLoading(waiting); return; }
    setLoading(true);
    void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, enabled, blocked, waiting, user?.id]);

  return { data, error, loading: loading && !blocked, needsLogin: blocked, reload, setData };
}

/** Runs an async action with busy flag + visible error. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const busyRef = useRef(false);
  const run = useCallback(async <T,>(fn: () => Promise<T>): Promise<T | undefined> => {
    if (busyRef.current) return undefined;
    busyRef.current = true; setBusy(true); setError(null);
    try { return await fn(); } catch (e) {
      if ((e as Error)?.name !== "AuthCancelled") setError(errorMessage(e));
      return undefined;
    } finally { busyRef.current = false; setBusy(false); }
  }, []);
  return { busy, error, run, setError };
}

export function useOnline(): boolean {
  const [on, setOn] = useState(typeof navigator === "undefined" ? true : navigator.onLine);
  useEffect(() => {
    const up = () => setOn(true), down = () => setOn(false);
    window.addEventListener("online", up); window.addEventListener("offline", down);
    return () => { window.removeEventListener("online", up); window.removeEventListener("offline", down); };
  }, []);
  return on;
}

/** Ticking clock for countdowns. */
export function useNow(ms = 1000): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => { const t = setInterval(() => setNow(Date.now()), ms); return () => clearInterval(t); }, [ms]);
  return now;
}
