import { useEffect, useRef } from "react";

/**
 * Calls `fn` immediately and then every `ms` (sequentially, never overlapping).
 * `trigger()` runs an extra poll right away. Pauses while the tab is hidden.
 */
export function usePolling(fn: () => Promise<void>, ms: number, enabled: boolean) {
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const kick = useRef<() => void>(() => {});

  useEffect(() => {
    if (!enabled) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let running = false;
    let again = false;

    const schedule = () => { if (!stopped) timer = setTimeout(tick, ms); };
    async function tick() {
      if (stopped) return;
      if (running) { again = true; return; }
      running = true;
      clearTimeout(timer);
      try { await fnRef.current(); } catch { /* handled by caller */ }
      running = false;
      if (again) { again = false; void tick(); return; }
      schedule();
    }
    kick.current = () => { void tick(); };
    const onVis = () => { if (document.visibilityState === "visible") void tick(); };
    document.addEventListener("visibilitychange", onVis);
    window.addEventListener("online", onVis);
    void tick();
    return () => { stopped = true; clearTimeout(timer); document.removeEventListener("visibilitychange", onVis); window.removeEventListener("online", onVis); };
  }, [ms, enabled]);

  return () => kick.current();
}
