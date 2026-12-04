import { Api, ApiError, configFromBranch, lineTotal, newId, priceOrder, toLineInput, unitPrice, type Branch, type BranchMenu, type CartLine, type DiscountSpec, type Order, type OrderType, type SyncOp, type Table, type Totals } from "@ros/api-client";
import { Connectivity, kv, Outbox } from "@ros/offline";

/** A snapshot of a line that is safe to persist (no live menu references needed to render it). */
export interface LocalLine {
  id: string; itemId: string; name: string; variantName: string; modifierNames: string[];
  unitCents: number; qty: number; note: string; input: ReturnType<typeof toLineInput>;
}
export interface LocalPayment { id: string; method: string; amountCents: number; tenderedCents?: number; changeCents: number; reference?: string }
export interface LocalOrder {
  id: string; branchId: string; type: OrderType; tableId?: string; tableName?: string;
  lines: LocalLine[]; created: boolean; sentLineIds: string[];
  localRef: string; createdAt: string; customerName?: string; note?: string;
  discount: DiscountSpec; payments: LocalPayment[]; totals: Totals;
  serverNo?: number; status: "open" | "paid" | "closed"; needsReview?: boolean;
}

export interface Snapshot {
  online: boolean; pending: number; failed: number; syncing: boolean;
  menu: BranchMenu | null; branch: Branch | null; tables: Table[]; open: LocalOrder[];
  lastSyncAt: number | null; review: number;
}

const K = { menu: "menu", branch: "branch", tables: "tables", open: "openOrders", counter: "localCounter" };

export function toLocalLine(l: CartLine): LocalLine {
  const mods: string[] = [];
  for (const g of l.item.modifier_groups) for (const m of g.modifiers) if (l.modifierIds.includes(m.id)) mods.push(m.name);
  return {
    id: l.id, itemId: l.item.id, name: l.item.name, variantName: l.item.variants.find((v) => v.id === l.variantId)?.name ?? "",
    modifierNames: mods, unitCents: unitPrice(l), qty: l.qty, note: l.note, input: toLineInput(l),
  };
}

/**
 * Single source of truth for the POS. All writes go through the outbox so a sale
 * is durable the moment the cashier confirms it, and are replayed idempotently.
 */
export class PosStore {
  readonly outbox = new Outbox();
  readonly conn: Connectivity;
  private s: Snapshot = { online: true, pending: 0, failed: 0, syncing: false, menu: null, branch: null, tables: [], open: [], lastSyncAt: null, review: 0 };
  private subs = new Set<() => void>();
  private branchId: string | null = null;

  constructor(readonly api: Api) {
    this.conn = new Connectivity(async () => {
      // A hung connection must count as offline, so the probe has a hard timeout.
      const ctl = new AbortController(); const t = setTimeout(() => ctl.abort(), 3000);
      try { const r = await fetch((api.baseUrl || "") + "/healthz", { cache: "no-store", signal: ctl.signal }); return r.ok; } catch { return false; } finally { clearTimeout(t); }
    });
    this.s.online = this.conn.online;
    this.conn.subscribe((o) => { this.patch({ online: o }); if (o) void this.sync(); });
    this.outbox.subscribe(() => void this.refreshCounts());
  }

  // ---- subscription (useSyncExternalStore friendly: snapshot is replaced immutably) ----
  subscribe = (l: () => void) => { this.subs.add(l); return () => this.subs.delete(l); };
  getSnapshot = () => this.s;
  private patch(p: Partial<Snapshot>) { this.s = { ...this.s, ...p }; this.subs.forEach((l) => l()); }

  async refreshCounts() {
    const all = await this.outbox.all();
    this.patch({ pending: all.filter((o) => !o.failed).length, failed: all.filter((o) => o.failed).length });
  }

  /** Load cached data immediately (works offline), then refresh from the server when reachable. */
  async start(branchId: string) {
    this.branchId = branchId;
    const [menu, branch, tables, open] = await Promise.all([
      kv.get<BranchMenu>(`${K.menu}:${branchId}`), kv.get<Branch>(`${K.branch}:${branchId}`),
      kv.get<Table[]>(`${K.tables}:${branchId}`), kv.get<LocalOrder[]>(`${K.open}:${branchId}`),
    ]);
    this.patch({ menu: menu ?? null, branch: branch ?? null, tables: tables ?? [], open: open ?? [] });
    await this.refreshCounts();
    this.conn.start();
    if (this.conn.online) { await this.sync(); await this.refreshReference(); }
  }

  stop() { this.conn.stop(); }

  /** Re-download menu/tables/branch config. A drifted offline copy is replaced; server wins on price. */
  async refreshReference() {
    const b = this.branchId; if (!b) return;
    try {
      const [menu, branches, tables] = await Promise.all([this.api.branchMenu(b), this.api.branches(), this.api.tables(b)]);
      const branch = branches.find((x) => x.id === b) ?? null;
      await Promise.all([kv.set(`${K.menu}:${b}`, menu), kv.set(`${K.branch}:${b}`, branch), kv.set(`${K.tables}:${b}`, tables)]);
      this.patch({ menu, branch, tables });
    } catch (e) { this.noteError(e); }
  }

  private noteError(e: unknown) { if (e instanceof ApiError && e.isNetwork) { this.conn.set(false); } }

  // ---- sync ----
  async sync() {
    if (this.s.syncing) return;
    this.patch({ syncing: true });
    try {
      const r = await this.outbox.flush({ sync: (ops: SyncOp[]) => this.api.sync(ops) });
      if (r.networkDown) this.conn.set(false); else if (r.synced > 0 || r.failed > 0 || r.retry === 0) this.conn.set(true);
      if (r.synced > 0) {
        this.patch({ lastSyncAt: Date.now(), review: this.s.review + r.review });
        await this.reconcileOpenOrders();
      }
    } finally { this.patch({ syncing: false }); await this.refreshCounts(); }
  }

  /** After syncing, pull server order numbers/status for local orders that were created here. */
  private async reconcileOpenOrders() {
    const open = [...this.s.open]; let changed = false;
    for (const o of open) {
      if (!o.created || o.serverNo) continue;
      try {
        const s = await this.api.order(o.id);
        o.serverNo = s.order_no; o.needsReview = s.needs_review; changed = true;
        if (s.status === "completed" || s.status === "void" || s.status === "cancelled") o.status = "closed";
      } catch { /* not synced yet */ }
    }
    if (changed) await this.saveOpen(open);
  }

  private async saveOpen(open: LocalOrder[]) {
    this.patch({ open });
    if (this.branchId) await kv.set(`${K.open}:${this.branchId}`, open);
  }

  // ---- local numbering for offline orders ----
  private async nextLocalRef(): Promise<string> {
    const day = new Date().toISOString().slice(5, 10).replace("-", "");
    const cur = (await kv.get<{ day: string; n: number }>(K.counter)) ?? { day, n: 0 };
    const n = cur.day === day ? cur.n + 1 : 1;
    await kv.set(K.counter, { day, n });
    const dev = (localStorage.getItem("ros.device") ?? (() => { const d = Math.random().toString(36).slice(2, 4).toUpperCase(); localStorage.setItem("ros.device", d); return d; })());
    return `${dev}-${day}-${n}`;
  }

  private retotal(o: LocalOrder): Totals {
    const sub = o.lines.reduce((a, l) => a + l.unitCents * l.qty, 0);
    const cfg = this.s.branch ? configFromBranch(this.s.branch) : { taxRateBps: 0, serviceChargeBps: 0, taxInclusive: false, rounding: false };
    return priceOrder(sub, o.discount, cfg);
  }

  // ---- order operations ----
  /** Create (or extend) an order and send it to the kitchen. Durable immediately. */
  async sendOrder(args: { existing?: LocalOrder; cart: CartLine[]; type: OrderType; table?: Table; discount?: DiscountSpec; customerName?: string; note?: string }): Promise<LocalOrder> {
    const b = this.branchId!;
    const lines = args.cart.map(toLocalLine);
    if (lines.length === 0) throw new Error("Add at least one item");
    let o = args.existing;
    if (!o) {
      o = {
        id: newId(), branchId: b, type: args.type, tableId: args.table?.id, tableName: args.table?.name, lines: [], created: false, sentLineIds: [],
        localRef: await this.nextLocalRef(), createdAt: new Date().toISOString(), customerName: args.customerName, note: args.note,
        discount: args.discount ?? {}, payments: [], totals: priceOrder(0, {}, { taxRateBps: 0, serviceChargeBps: 0, taxInclusive: false, rounding: false }), status: "open",
      };
    }
    const fresh = lines.filter((l) => !o!.lines.some((x) => x.id === l.id));
    o.lines = [...o.lines, ...fresh];
    if (args.discount) o.discount = args.discount;
    o.totals = this.retotal(o);
    if (!o.created) {
      await this.outbox.enqueue({
        id: newId(), type: "order.create", payload: {
          id: o.id, branch_id: b, type: o.type, table_id: o.tableId, lines: o.lines.map((l) => l.input), place: true, local_ref: o.localRef,
          client_created_at: o.createdAt, customer_name: o.customerName ?? "", note: o.note ?? "",
          discount_percent_bps: o.discount.percentBps ?? 0, discount_fixed_cents: o.discount.fixedCents ?? 0,
        },
      });
      o.created = true; o.sentLineIds = o.lines.map((l) => l.id);
    } else if (fresh.length) {
      await this.outbox.enqueue({ id: newId(), type: "order.add_lines", payload: { order_id: o.id, lines: fresh.map((l) => l.input) } });
      o.sentLineIds = [...o.sentLineIds, ...fresh.map((l) => l.id)];
    }
    await this.saveOpen([o, ...this.s.open.filter((x) => x.id !== o!.id)]);
    void this.sync();
    return o;
  }

  async pay(orderId: string, p: Omit<LocalPayment, "id" | "changeCents">): Promise<LocalOrder> {
    const o = this.s.open.find((x) => x.id === orderId); if (!o) throw new Error("Order not found");
    const paid = o.payments.reduce((a, x) => a + x.amountCents, 0);
    if (p.amountCents <= 0 || p.amountCents > o.totals.total - paid) throw new Error("Amount must be between 0.01 and the balance due");
    const pay: LocalPayment = { ...p, id: newId(), changeCents: p.method === "cash" && p.tenderedCents ? Math.max(0, p.tenderedCents - p.amountCents) : 0 };
    await this.outbox.enqueue({
      id: newId(), type: "payment.take", payload: {
        order_id: o.id, id: pay.id, method: pay.method, amount_cents: pay.amountCents,
        tendered_cents: pay.method === "cash" ? pay.tenderedCents : undefined, reference: pay.reference ?? "",
      },
    });
    o.payments = [...o.payments, pay];
    if (paid + pay.amountCents >= o.totals.total) o.status = "paid";
    await this.saveOpen([...this.s.open.map((x) => (x.id === o.id ? { ...o } : x))]);
    void this.sync();
    return o;
  }

  /** Remove a finished order from the "open" list (it stays in server history). */
  async dismissOrder(id: string) { await this.saveOpen(this.s.open.filter((o) => o.id !== id)); }

  /** Cancel an unsent/empty local order. Placed orders must be voided by a manager online. */
  async markServed(orderId: string) {
    await this.outbox.enqueue({ id: newId(), type: "order.status", payload: { order_id: orderId, status: "served", reason: "" } });
    void this.sync();
  }

  async serverOrder(id: string): Promise<Order> { return this.api.order(id); }
}
