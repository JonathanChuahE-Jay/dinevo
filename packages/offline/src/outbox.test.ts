import { beforeEach, describe, expect, it } from "vitest";
import type { SyncOp, SyncResult } from "@ros/api-client";
import { Outbox, resetDb } from "./index";

const op = (type: SyncOp["type"], payload: any, id = crypto.randomUUID()): SyncOp => ({ id, type, payload });

/** A fake idempotent server. */
function fakeServer(opts: { failTypes?: Record<string, string>; down?: () => boolean } = {}) {
  const applied = new Set<string>();
  const log: string[] = [];
  return {
    applied, log,
    async sync(ops: SyncOp[]) {
      if (opts.down?.()) throw Object.assign(new Error("offline"), { isNetwork: true, status: 0 });
      const results: SyncResult[] = ops.map((o) => {
        const bad = opts.failTypes?.[o.type];
        if (bad) return { id: o.id, status: "error", code: bad, message: bad };
        const key = (o.payload as any).id ?? o.id;
        if (!applied.has(key)) { applied.add(key); log.push(o.type); }
        return { id: o.id, status: "ok" };
      });
      return { results };
    },
  };
}

beforeEach(async () => { await resetDb(); });

describe("Outbox", () => {
  it("persists ops and preserves order", async () => {
    const ob = new Outbox();
    await ob.enqueue(op("order.create", { id: "o1" }));
    await ob.enqueue(op("payment.take", { order_id: "o1", id: "p1" }));
    expect((await ob.all()).map((o) => o.type)).toEqual(["order.create", "payment.take"]);
    expect(await ob.pendingCount()).toBe(2);
  });

  it("survives a 'restart' (new Outbox instance reads the same store)", async () => {
    await new Outbox().enqueue(op("order.create", { id: "o1" }));
    expect(await new Outbox().pendingCount()).toBe(1);
  });

  it("flushes in order and clears the queue", async () => {
    const ob = new Outbox(); const srv = fakeServer();
    await ob.enqueue(op("order.create", { id: "o1" }));
    await ob.enqueue(op("payment.take", { order_id: "o1", id: "p1" }));
    const s = await ob.flush(srv);
    expect(s.synced).toBe(2);
    expect(srv.log).toEqual(["order.create", "payment.take"]);
    expect(await ob.pendingCount()).toBe(0);
  });

  it("keeps everything when the network is down, then recovers without duplicates", async () => {
    const ob = new Outbox(); let down = true; const srv = fakeServer({ down: () => down });
    await ob.enqueue(op("order.create", { id: "o1" }));
    await ob.enqueue(op("payment.take", { order_id: "o1", id: "p1" }));
    const s1 = await ob.flush(srv);
    expect(s1.networkDown).toBe(true);
    expect(await ob.pendingCount()).toBe(2);
    down = false;
    await ob.flush(srv);
    await ob.flush(srv); // extra flush is harmless
    expect(srv.log).toEqual(["order.create", "payment.take"]);
    expect(await ob.pendingCount()).toBe(0);
  });

  it("re-sends ops whose response was lost (server applied but client never saw ok)", async () => {
    const ob = new Outbox(); const srv = fakeServer();
    await ob.enqueue(op("order.create", { id: "o1" }));
    // Simulate: server applied it, but the response was lost.
    await srv.sync([{ id: "x", type: "order.create", payload: { id: "o1" } }]);
    await ob.flush(srv);
    expect(srv.log).toEqual(["order.create"]); // not applied twice
    expect(await ob.pendingCount()).toBe(0);
  });

  it("parks a rejected order and its dependents, while other orders keep syncing", async () => {
    const ob = new Outbox();
    const calls: SyncOp[] = [];
    const rejected = new Set<string>();
    // Realistic server: a rejected create means later ops on that order get not_found.
    const srv = {
      async sync(ops: SyncOp[]) {
        calls.push(...ops);
        return { results: ops.map((o): SyncResult => {
          const p = o.payload as any;
          if (o.type === "order.create" && p.id === "bad") { rejected.add("bad"); return { id: o.id, status: "error", code: "bad_request", message: "nope" }; }
          if (p.order_id && rejected.has(p.order_id)) return { id: o.id, status: "error", code: "not_found", message: "order not found" };
          return { id: o.id, status: "ok" };
        }) };
      },
    };
    await ob.enqueue(op("order.create", { id: "bad" }));
    await ob.enqueue(op("order.create", { id: "good" }));
    await ob.enqueue(op("payment.take", { order_id: "bad", id: "p-bad" }));
    await ob.enqueue(op("payment.take", { order_id: "good", id: "p-good" }));
    const s = await ob.flush(srv);
    expect(s.synced).toBe(2);   // good order + its payment
    expect(s.failed).toBe(2);   // bad order + its payment, parked for a human
    expect((await ob.failed()).map((o) => (o.payload as any).id).sort()).toEqual(["bad", "p-bad"]);
    expect(await ob.pendingCount()).toBe(0);
    // Later ops for the blocked order are held locally and never sent.
    await ob.enqueue(op("order.status", { order_id: "bad", status: "served" }));
    calls.length = 0;
    await ob.flush(srv);
    expect(calls.length).toBe(0);
    expect(await ob.pendingCount()).toBe(1);
  });

  it("treats a server 5xx-style retry as transient and keeps the op", async () => {
    const ob = new Outbox();
    const srv = { async sync(ops: SyncOp[]) { return { results: ops.map((o): SyncResult => ({ id: o.id, status: "error", code: "internal", retry: true })) }; } };
    await ob.enqueue(op("order.create", { id: "o1" }));
    const s = await ob.flush(srv);
    expect(s.retry).toBe(1);
    expect(await ob.pendingCount()).toBe(1);
    expect((await ob.all())[0].attempts).toBe(1);
  });

  it("concurrent flushes share a single run (no double send)", async () => {
    const ob = new Outbox(); const srv = fakeServer(); let calls = 0;
    const counting = { sync: async (o: SyncOp[]) => { calls++; return srv.sync(o); } };
    await ob.enqueue(op("order.create", { id: "o1" }));
    await Promise.all([ob.flush(counting), ob.flush(counting), ob.flush(counting)]);
    expect(calls).toBe(1);
  });

  it("counts needs_review results", async () => {
    const ob = new Outbox();
    const srv = { async sync(ops: SyncOp[]) { return { results: ops.map((o): SyncResult => ({ id: o.id, status: "ok", needs_review: true })) }; } };
    await ob.enqueue(op("order.create", { id: "o1" }));
    expect((await ob.flush(srv)).review).toBe(1);
  });
});
