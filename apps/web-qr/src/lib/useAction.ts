import { useCallback, useEffect, useRef, useState } from "react";
import { errMsg, isNetworkError } from "./errors";
import { setOffline } from "./netstatus";

/**
 * Runs an async action with a busy flag and a visible error message.
 * Double submits are blocked synchronously (a ref, not just state).
 */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const lock = useRef(false);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const run = useCallback(async <T,>(fn: () => Promise<T>): Promise<T | undefined> => {
    if (lock.current) return undefined;
    lock.current = true;
    setBusy(true);
    setError(null);
    try {
      const r = await fn();
      setOffline(false);
      return r;
    } catch (e) {
      if (isNetworkError(e)) setOffline(true);
      if (alive.current) setError(errMsg(e));
      return undefined;
    } finally {
      lock.current = false;
      if (alive.current) setBusy(false);
    }
  }, []);

  return { busy, error, run, setError };
}
