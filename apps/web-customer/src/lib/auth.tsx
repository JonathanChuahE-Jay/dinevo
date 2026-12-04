import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ApiError, type CustomerProfile } from "@ros/api-client";
import { api, PUSH_TOKEN_KEY } from "./api";
import { AuthCancelled, isUnauthorized } from "./errors";
import { AuthSheet } from "../screens/AuthSheet";

interface Auth {
  user: CustomerProfile | null;
  ready: boolean;
  /** Resolves when logged in (opens the sign-in sheet if needed); rejects with AuthCancelled. */
  requireAuth: () => Promise<void>;
  /** Run an authenticated action: prompts for login when needed / on 401, then retries once. */
  guard: <T>(fn: () => Promise<T>) => Promise<T>;
  setUser: (u: CustomerProfile | null) => void;
  logout: () => void;
}

const Ctx = createContext<Auth | null>(null);
export function useAuth(): Auth {
  const a = useContext(Ctx);
  if (!a) throw new Error("useAuth outside AuthProvider");
  return a;
}

async function registerPushToken() {
  let token: string | null = null;
  try { token = localStorage.getItem(PUSH_TOKEN_KEY); } catch { /* ignore */ }
  if (!token || token.length < 8) return; // no push token available on this device
  try { await api.post("/customer/push-token", { token, platform: "web" }); } catch { /* best effort */ }
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUserState] = useState<CustomerProfile | null>(null);
  const [ready, setReady] = useState(!api.authenticated);
  const [open, setOpen] = useState(false);
  const waiters = useRef<{ resolve: () => void; reject: (e: unknown) => void }[]>([]);
  const userRef = useRef<CustomerProfile | null>(null);

  const setUser = useCallback((u: CustomerProfile | null) => { userRef.current = u; setUserState(u); }, []);

  useEffect(() => {
    api.onAuthLost = () => { if (!api.authenticated) setUser(null); };
    if (!api.authenticated) return;
    let alive = true;
    api.customerMe()
      .then((p) => { if (alive) { setUser(p); void registerPushToken(); } })
      .catch((e) => { if (alive && e instanceof ApiError && !e.isNetwork && e.status < 500) { api.logoutCustomer(); setUser(null); } })
      .finally(() => { if (alive) setReady(true); });
    return () => { alive = false; };
  }, [setUser]);

  const requireAuth = useCallback(() => {
    if (userRef.current && api.authenticated) return Promise.resolve();
    return new Promise<void>((resolve, reject) => { waiters.current.push({ resolve, reject }); setOpen(true); });
  }, []);

  const finish = useCallback((p: CustomerProfile | null) => {
    setOpen(false);
    const ws = waiters.current; waiters.current = [];
    if (p) { setUser(p); void registerPushToken(); ws.forEach((w) => w.resolve()); }
    else ws.forEach((w) => w.reject(new AuthCancelled()));
  }, [setUser]);

  const guard = useCallback(async <T,>(fn: () => Promise<T>): Promise<T> => {
    if (!userRef.current || !api.authenticated) await requireAuth();
    try { return await fn(); } catch (e) {
      if (!isUnauthorized(e)) throw e;
      api.logoutCustomer(); setUser(null);
      await requireAuth();
      return fn();
    }
  }, [requireAuth, setUser]);

  const logout = useCallback(() => { api.logoutCustomer(); setUser(null); }, [setUser]);

  const value = useMemo<Auth>(() => ({ user, ready, requireAuth, guard, setUser, logout }), [user, ready, requireAuth, guard, setUser, logout]);
  return (
    <Ctx.Provider value={value}>
      {children}
      {open && <AuthSheet onDone={finish} />}
    </Ctx.Provider>
  );
}
