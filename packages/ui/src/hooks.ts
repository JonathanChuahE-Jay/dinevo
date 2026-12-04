import { useCallback, useEffect, useRef, useState } from "react";

/** Load data on mount and when deps change; exposes reload. */
export function useLoad<T>(fn: () => Promise<T>, deps: unknown[] = []) {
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
    } catch (e: any) { if (my === seq.current) setError(e?.message ?? String(e)); }
    finally { if (my === seq.current) setLoading(false); }
  }, []);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { setLoading(true); void reload(); }, deps);
  return { data, error, loading, reload, setData };
}

/** Live branch events over WebSocket with automatic reconnect. Calls onEvent for every message. */
export function useLiveEvents(urlFn: () => string | null, onEvent: () => void, deps: unknown[] = []) {
  const [connected, setConnected] = useState(false);
  const cb = useRef(onEvent); cb.current = onEvent;
  useEffect(() => {
    let ws: WebSocket | null = null; let stop = false; let retry = 1000; let timer: any;
    const open = () => {
      const url = urlFn(); if (!url || stop) return;
      ws = new WebSocket(url);
      ws.onopen = () => { retry = 1000; setConnected(true); cb.current(); }; // resync after (re)connect
      ws.onmessage = () => cb.current();
      ws.onclose = () => { setConnected(false); if (!stop) { timer = setTimeout(open, retry); retry = Math.min(retry * 2, 15000); } };
      ws.onerror = () => ws?.close();
    };
    open();
    return () => { stop = true; clearTimeout(timer); ws?.close(); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);
  return connected;
}

export function useInterval(fn: () => void, ms: number) {
  const ref = useRef(fn); ref.current = fn;
  useEffect(() => { const t = setInterval(() => ref.current(), ms); return () => clearInterval(t); }, [ms]);
}
