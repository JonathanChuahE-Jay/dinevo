import { useCallback, useEffect, useId, useRef, useState, type SetStateAction } from "react";
import { QueryClient, useQuery } from "@tanstack/react-query";

const loadClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0, refetchOnWindowFocus: false } } });

/** Load data on mount and when deps change; exposes reload. */
export function useLoad<T>(fn: () => Promise<T>, deps: unknown[] = []) {
  const id = useId();
  const fnRef = useRef(fn); fnRef.current = fn;
  // Instance-scoped keys prevent one user's/branch's response leaking into another view.
  const queryKey = ["view-load", id, ...deps];
  const query = useQuery<T>({ queryKey, queryFn: () => fnRef.current() }, loadClient);
  const reload = useCallback(async () => {
    // An initial in-flight read may predate a mutation. Do not deduplicate its refresh.
    await loadClient.cancelQueries({ queryKey, exact: true });
    await query.refetch();
  }, [query.refetch, id, ...deps]);
  const setData = (value: SetStateAction<T | null>) => {
    loadClient.setQueryData<T | null>(queryKey, (old) => typeof value === "function" ? (value as (old: T | null) => T | null)(old ?? null) : value);
  };
  return { data: query.data ?? null, error: query.error == null ? null : query.error instanceof Error ? query.error.message : String(query.error), loading: query.isPending, reload, setData };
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
