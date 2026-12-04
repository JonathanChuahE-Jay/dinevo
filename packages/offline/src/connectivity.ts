/**
 * "Online" must mean the API is actually reachable, not just that the OS has a
 * network interface. navigator.onLine only gates the cheap path; a failed
 * request flips us offline and a successful probe flips us back.
 */
export type Listener = (online: boolean) => void;

export class Connectivity {
  private _online = typeof navigator === "undefined" ? true : navigator.onLine;
  private listeners = new Set<Listener>();
  private timer: ReturnType<typeof setInterval> | null = null;

  constructor(private probe: () => Promise<boolean>, private intervalMs = 8000) {}

  get online() { return this._online; }

  subscribe(l: Listener): () => void {
    this.listeners.add(l);
    return () => this.listeners.delete(l);
  }

  set(online: boolean) {
    if (online === this._online) return;
    this._online = online;
    this.listeners.forEach((l) => l(online));
  }

  start() {
    if (typeof window !== "undefined") {
      window.addEventListener("offline", () => this.set(false));
      window.addEventListener("online", () => void this.check());
    }
    this.timer = setInterval(() => void this.check(), this.intervalMs);
    void this.check();
  }

  stop() { if (this.timer) clearInterval(this.timer); }

  async check(): Promise<boolean> {
    let ok = false;
    try { ok = await this.probe(); } catch { ok = false; }
    this.set(ok);
    return ok;
  }
}
