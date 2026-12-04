import type { SyncOp, SyncResult } from "@ros/api-client";
import { tx } from "./db";

export interface QueuedOp extends SyncOp {
  seq?: number;
  queuedAt: number;
  attempts: number;
  lastError?: string;
  /** Set when the server rejected the op permanently; needs human attention. */
  failed?: { code: string; message: string };
  needsReview?: boolean;
}

export interface SyncTransport {
  sync(ops: SyncOp[]): Promise<{ results: SyncResult[] }>;
}

const MAX_BATCH = 50;

/**
 * Durable queue of operations to replay on the server.
 *
 * Guarantees:
 *  - Ops are persisted before the UI proceeds, so a crash cannot lose a sale.
 *  - Order is preserved (a payment never overtakes its order).
 *  - The server is idempotent on client UUIDs, so retrying after a lost
 *    response is always safe: we only delete an op after an explicit "ok".
 *  - A permanently rejected op is parked as `failed` and surfaced to the user;
 *    ops that depend on the same order are parked with it so nothing is applied
 *    out of order. Other orders keep flowing.
 */
export class Outbox {
  private running: Promise<SyncSummary> | null = null;
  private listeners = new Set<() => void>();

  subscribe(l: () => void) { this.listeners.add(l); return () => this.listeners.delete(l); }
  private emit() { this.listeners.forEach((l) => l()); }

  async enqueue(op: SyncOp): Promise<void> {
    const rec: QueuedOp = { ...op, queuedAt: Date.now(), attempts: 0 };
    await tx("outbox", "readwrite", (s) => { s.add(rec); });
    this.emit();
  }

  async all(): Promise<QueuedOp[]> {
    return ((await tx<QueuedOp[]>("outbox", "readonly", (s) => s.getAll() as IDBRequest<QueuedOp[]>)) ?? []).sort((a, b) => a.seq! - b.seq!);
  }

  async pendingCount(): Promise<number> { return (await this.all()).filter((o) => !o.failed).length; }
  async failed(): Promise<QueuedOp[]> { return (await this.all()).filter((o) => !!o.failed); }

  /** Remove a parked op after the user has dealt with it. */
  async dismiss(seq: number) { await tx("outbox", "readwrite", (s) => { s.delete(seq); }); this.emit(); }

  private async update(rec: QueuedOp) { await tx("outbox", "readwrite", (s) => { s.put(rec); }); }

  /** Order id an op acts on, used to keep an order's ops together. */
  static orderKey(op: SyncOp): string | null {
    const p = op.payload as any;
    if (!p) return null;
    if (op.type === "order.create") return p.id ?? null;
    if (p.order_id) return p.order_id;
    return null;
  }

  /** Push everything pending. Safe to call concurrently; callers share one run. */
  flush(transport: SyncTransport): Promise<SyncSummary> {
    if (this.running) return this.running;
    this.running = this.doFlush(transport).finally(() => { this.running = null; this.emit(); });
    return this.running;
  }

  private async doFlush(transport: SyncTransport): Promise<SyncSummary> {
    const summary: SyncSummary = { synced: 0, failed: 0, retry: 0, review: 0, networkDown: false };
    for (;;) {
      const all = await this.all();
      const blockedOrders = new Set(all.filter((o) => o.failed).map((o) => Outbox.orderKey(o)).filter(Boolean) as string[]);
      const batch = all.filter((o) => !o.failed && !(Outbox.orderKey(o) && blockedOrders.has(Outbox.orderKey(o)!))).slice(0, MAX_BATCH);
      if (batch.length === 0) return summary;

      let resp: { results: SyncResult[] };
      try {
        resp = await transport.sync(batch.map(({ id, type, payload }) => ({ id, type, payload })));
      } catch (e: any) {
        if (e?.isNetwork || e?.status === 0) summary.networkDown = true;
        summary.retry += batch.length;
        for (const o of batch) { o.attempts++; o.lastError = String(e?.message ?? e); await this.update(o); }
        return summary; // stop; try again later
      }
      const byId = new Map(resp.results.map((r) => [r.id, r]));
      let progressed = false;
      let transient = false;
      for (const o of batch) {
        const r = byId.get(o.id);
        if (!r) { transient = true; continue; } // no verdict: keep and retry
        if (r.status === "ok") {
          await tx("outbox", "readwrite", (s) => { s.delete(o.seq!); });
          summary.synced++; progressed = true;
          if (r.needs_review) summary.review++;
        } else if (r.retry) {
          o.attempts++; o.lastError = r.message; await this.update(o); summary.retry++; transient = true;
        } else {
          o.failed = { code: r.code ?? "error", message: r.message ?? "rejected" };
          await this.update(o); summary.failed++; progressed = true;
        }
      }
      if (transient) return summary; // retry later; never hot-loop on transient errors
    }
  }
}

export interface SyncSummary { synced: number; failed: number; retry: number; review: number; networkDown: boolean }
