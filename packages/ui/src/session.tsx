import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { Api, ApiError, localStorageTokens, type Me } from "@ros/api-client";

interface Session {
  api: Api;
  me: Me | null;
  loading: boolean;
  can: (perm: string) => boolean;
  refreshMe: () => Promise<void>;
  logout: () => Promise<void>;
  branchId: string | null;
  setBranchId: (id: string) => void;
}

const Ctx = createContext<Session | null>(null);
export const useSession = () => {
  const s = useContext(Ctx);
  if (!s) throw new Error("useSession outside SessionProvider");
  return s;
};

export function createApi(storageKey: string): Api {
  const base = (import.meta as any).env?.VITE_API_URL ?? "";
  return new Api(base, localStorageTokens(storageKey));
}

export function SessionProvider({ api, children, login }: { api: Api; children: ReactNode; login: ReactNode }) {
  const [me, setMe] = useState<Me | null>(null);
  const [loading, setLoading] = useState(api.authenticated);
  const [authed, setAuthed] = useState(api.authenticated);
  const [branchId, setBranch] = useState<string | null>(() => localStorage.getItem("ros.branch"));

  const meKey = "ros.me";
  const refreshMe = useCallback(async () => {
    if (!api.authenticated) { setMe(null); setAuthed(false); setLoading(false); return; }
    try {
      const m = await api.me();
      localStorage.setItem(meKey, JSON.stringify(m));
      setMe(m);
      setAuthed(true);
      setBranch((cur) => m.branch_id ?? cur);
    } catch (e) {
      if (e instanceof ApiError && !e.isNetwork && e.status === 401) {
        // Definitively rejected: log out.
        localStorage.removeItem(meKey); setMe(null); setAuthed(false);
      } else {
        // Offline (or server down) at start-up must not lock the till: reuse the last
        // known profile. The server re-checks permissions on every request once online.
        try {
          const cached = JSON.parse(localStorage.getItem(meKey) || "null") as Me | null;
          if (cached) { setMe((cur) => cur ?? cached); setAuthed(true); setBranch((cur) => cached.branch_id ?? cur); }
        } catch { /* corrupt cache: fall through to the retry screen */ }
      }
    } finally { setLoading(false); }
  }, [api]);

  useEffect(() => { api.onAuthLost = () => { setMe(null); setAuthed(false); }; void refreshMe(); }, [api, refreshMe]);

  const setBranchId = useCallback((id: string) => { localStorage.setItem("ros.branch", id); setBranch(id); }, []);
  const value = useMemo<Session>(() => ({
    api, me, loading, branchId,
    can: (p) => !!me && (me.permissions.includes("*") || me.permissions.includes(p)),
    refreshMe,
    logout: async () => { await api.logout(); localStorage.removeItem(meKey); setMe(null); setAuthed(false); },
    setBranchId,
  }), [api, me, loading, branchId, refreshMe, setBranchId]);

  if (loading) return <div className="center muted" role="status" aria-label="Loading your workspace"><div className="login grid"><span>Loading your workspace…</span><div className="skeleton" /><div className="skeleton" /><div className="skeleton" /></div></div>;
  if (!authed) return <Ctx.Provider value={value}>{login}</Ctx.Provider>;
  if (!me) return <div className="center"><div className="card"><p>Cannot reach the server.</p><button onClick={() => void refreshMe()}>Retry</button></div></div>;
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}
