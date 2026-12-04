import { useSyncExternalStore } from "react";

let offline = false;
const subs = new Set<() => void>();

export function setOffline(v: boolean) {
  if (offline === v) return;
  offline = v;
  subs.forEach((f) => f());
}
export const isOffline = () => offline;

export function useOffline(): boolean {
  return useSyncExternalStore(
    (cb) => { subs.add(cb); return () => { subs.delete(cb); }; },
    () => offline,
    () => false,
  );
}
