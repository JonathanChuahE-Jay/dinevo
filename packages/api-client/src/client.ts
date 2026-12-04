import type {
  AdminMerchant, ApiErrorBody, AuditEntry, Branch, BranchMenu, Category, Ingredient, LoginResult, Me, MenuItem, ModifierGroup,
  Order, Payment, SalesRow, Shift, ShiftSummary, Staff, Station, StockRow, SyncOp, SyncResult, Table, Ticket, Tokens, CreateOrderInput, LineInput,
} from "./types";

export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string, public details?: Record<string, unknown>) {
    super(message);
  }
  /** True when the request never reached the server (offline, DNS, CORS...). */
  get isNetwork() { return this.status === 0; }
}

export interface TokenStore {
  get(): Tokens | null;
  set(t: Tokens | null): void;
}

export function localStorageTokens(key: string): TokenStore {
  return {
    get() { try { return JSON.parse(localStorage.getItem(key) || "null"); } catch { return null; } },
    set(t) { t ? localStorage.setItem(key, JSON.stringify(t)) : localStorage.removeItem(key); },
  };
}

export class Api {
  private refreshing: Promise<boolean> | null = null;
  onAuthLost: () => void = () => {};
  timeoutMs = 10000;

  constructor(public baseUrl: string, public tokens: TokenStore) {}

  get authenticated() { return !!this.tokens.get(); }

  async request<T>(method: string, path: string, body?: unknown, opts: { retryAuth?: boolean; raw?: boolean } = {}): Promise<T> {
    const t = this.tokens.get();
    let res: Response;
    // A stalled connection must surface as a network error (so the POS queues the
    // operation) instead of freezing the till. Writes are idempotent, so retrying is safe.
    const ctl = new AbortController();
    const timer = setTimeout(() => ctl.abort(), this.timeoutMs);
    try {
      res = await fetch(this.baseUrl + "/v1" + path, {
        method,
        signal: ctl.signal,
        headers: { ...(body !== undefined ? { "Content-Type": "application/json" } : {}), ...(t ? { Authorization: `Bearer ${t.access_token}` } : {}) },
        body: body !== undefined ? JSON.stringify(body) : undefined,
      });
    } catch (e) {
      throw new ApiError(0, "network", "Cannot reach the server");
    } finally {
      clearTimeout(timer);
    }
    if (res.status === 401 && opts.retryAuth !== false && t) {
      if (await this.refresh()) return this.request<T>(method, path, body, { ...opts, retryAuth: false });
      this.onAuthLost();
    }
    if (opts.raw) {
      if (!res.ok) throw new ApiError(res.status, "http", res.statusText);
      return (await res.text()) as unknown as T;
    }
    const text = await res.text();
    let data: any = null;
    try { data = text ? JSON.parse(text) : null; } catch { /* non-json */ }
    if (!res.ok) {
      const e: ApiErrorBody | undefined = data?.error;
      throw new ApiError(res.status, e?.code ?? "http", e?.message ?? res.statusText, e?.details);
    }
    return data as T;
  }

  /** Rotates the refresh token; concurrent callers share one attempt. */
  refresh(): Promise<boolean> {
    if (this.refreshing) return this.refreshing;
    this.refreshing = (async () => {
      const t = this.tokens.get();
      if (!t) return false;
      try {
        const n = await this.request<Tokens>("POST", "/auth/refresh", { refresh_token: t.refresh_token }, { retryAuth: false });
        this.tokens.set(n);
        return true;
      } catch (e) {
        // A network failure must not log the cashier out; only a definitive rejection does.
        if (e instanceof ApiError && !e.isNetwork && e.status < 500) this.tokens.set(null);
        return false;
      } finally {
        setTimeout(() => (this.refreshing = null), 0);
      }
    })();
    return this.refreshing;
  }

  /** Typed convenience wrappers over the raw request for the Phase 2-5 routes (see docs/api-routes.txt). */
  get<T = any>(path: string) { return this.request<T>("GET", path); }
  post<T = any>(path: string, body?: unknown) { return this.request<T>("POST", path, body ?? {}); }
  put<T = any>(path: string, body?: unknown) { return this.request<T>("PUT", path, body ?? {}); }
  patch<T = any>(path: string, body?: unknown) { return this.request<T>("PATCH", path, body ?? {}); }
  del<T = any>(path: string) { return this.request<T>("DELETE", path); }

  // ---- auth ----
  signup(b: { merchant_name: string; owner_name: string; email: string; password: string; branch_name?: string }) {
    return this.request<{ id: string; name: string; status: string }>("POST", "/auth/signup", b);
  }
  async login(email: string, password: string) {
    const r = await this.request<LoginResult>("POST", "/auth/login", { email, password }, { retryAuth: false });
    this.tokens.set(r.tokens);
    return r;
  }
  async pinLogin(merchant: string, staff_code: string, pin: string) {
    const r = await this.request<LoginResult>("POST", "/auth/pin-login", { merchant, staff_code, pin }, { retryAuth: false });
    this.tokens.set(r.tokens);
    return r;
  }
  async switchContext(membership_id: string) {
    const r = await this.request<LoginResult>("POST", "/auth/switch", { membership_id });
    this.tokens.set(r.tokens);
    return r;
  }
  async logout() {
    const t = this.tokens.get();
    this.tokens.set(null);
    if (t) { try { await this.request("POST", "/auth/logout", { refresh_token: t.refresh_token }, { retryAuth: false }); } catch { /* best effort */ } }
  }
  me() { return this.request<Me>("GET", "/auth/me"); }

  // ---- merchant ----
  merchant() { return this.request<{ id: string; name: string; slug: string; status: string; plan_code: string }>("GET", "/merchant"); }
  branches() { return this.request<Branch[]>("GET", "/branches"); }
  createBranch(b: Partial<Branch>) { return this.request<Branch>("POST", "/branches", b); }
  updateBranch(id: string, b: Partial<Branch>) { return this.request<Branch>("PATCH", `/branches/${id}`, b); }
  tables(branch: string) { return this.request<Table[]>("GET", `/branches/${branch}/tables`); }
  createTable(branch: string, b: { name: string; area?: string; seats?: number }) { return this.request<Table>("POST", `/branches/${branch}/tables`, b); }
  stations(branch: string) { return this.request<Station[]>("GET", `/branches/${branch}/stations`); }
  createStation(branch: string, name: string) { return this.request<Station>("POST", `/branches/${branch}/stations`, { name }); }
  staff() { return this.request<Staff[]>("GET", "/staff"); }
  roles() { return this.request<{ id: string; name: string; permissions: string[] }[]>("GET", "/roles"); }
  createStaff(b: { name: string; email: string; password?: string; role: string; branch_id?: string; staff_code?: string; pin?: string }) { return this.request<Staff>("POST", "/staff", b); }
  updateStaff(id: string, b: { active?: boolean; pin?: string; staff_code?: string }) { return this.request("PATCH", `/staff/${id}`, b); }
  audit(entity?: string) { return this.request<AuditEntry[]>("GET", "/audit" + (entity ? `?entity_type=${entity}` : "")); }

  // ---- menu ----
  categories() { return this.request<Category[]>("GET", "/menu/categories"); }
  createCategory(name: string, sort = 0) { return this.request<Category>("POST", "/menu/categories", { name, sort }); }
  items() { return this.request<MenuItem[]>("GET", "/menu/items"); }
  createItem(b: Partial<MenuItem>) { return this.request<MenuItem>("POST", "/menu/items", b); }
  updateItem(id: string, b: Partial<MenuItem>) { return this.request<MenuItem>("PATCH", `/menu/items/${id}`, b); }
  setAllergens(id: string, b: { status: string; allergens?: string[]; cross_contact?: string[]; ingredients_text?: string }) { return this.request<MenuItem>("PUT", `/menu/items/${id}/allergens`, b); }
  addVariant(id: string, b: { name: string; price_delta_cents: number }) { return this.request("POST", `/menu/items/${id}/variants`, b); }
  modifierGroups() { return this.request<ModifierGroup[]>("GET", "/menu/modifier-groups"); }
  createModifierGroup(b: { name: string; min_select: number; max_select: number }) { return this.request<ModifierGroup>("POST", "/menu/modifier-groups", b); }
  addModifier(group: string, b: { name: string; price_delta_cents: number }) { return this.request("POST", `/menu/modifier-groups/${group}/modifiers`, b); }
  setItemGroups(item: string, group_ids: string[]) { return this.request("PUT", `/menu/items/${item}/modifier-groups`, { group_ids }); }
  setBranchItem(branch: string, item: string, b: { price_cents?: number | null; available: boolean }) { return this.request("PUT", `/branches/${branch}/menu/items/${item}`, b); }
  branchMenu(branch: string) { return this.request<BranchMenu>("GET", `/branches/${branch}/menu`); }

  // ---- orders / payments ----
  createOrder(b: CreateOrderInput) { return this.request<Order>("POST", "/orders", b); }
  order(id: string) { return this.request<Order>("GET", `/orders/${id}`); }
  orders(branch: string, q: { active?: boolean; status?: string; day?: string } = {}) {
    const p = new URLSearchParams(); if (q.active) p.set("active", "true"); if (q.status) p.set("status", q.status); if (q.day) p.set("day", q.day);
    return this.request<Order[]>("GET", `/branches/${branch}/orders?${p}`);
  }
  addLines(id: string, lines: LineInput[]) { return this.request<Order>("POST", `/orders/${id}/lines`, { lines }); }
  placeOrder(id: string) { return this.request<Order>("POST", `/orders/${id}/place`); }
  setStatus(id: string, status: string, reason = "") { return this.request<Order>("POST", `/orders/${id}/status`, { status, reason }); }
  setDiscount(id: string, b: { percent_bps?: number; fixed_cents?: number; note?: string }) { return this.request<Order>("POST", `/orders/${id}/discount`, b); }
  cancelLine(id: string, line: string, reason: string) { return this.request<Order>("POST", `/orders/${id}/lines/${line}/cancel`, { reason }); }
  setLineStatus(id: string, line: string, status: string) { return this.request<Order>("POST", `/orders/${id}/lines/${line}/status`, { status }); }
  pay(id: string, b: { id: string; method: string; amount_cents: number; tendered_cents?: number; reference?: string }) {
    return this.request<{ payment: Payment; order: Order }>("POST", `/orders/${id}/payments`, b);
  }
  refund(paymentId: string, b: { id: string; amount_cents: number; reason: string }) {
    return this.request<{ order: Order }>("POST", `/payments/${paymentId}/refunds`, b);
  }
  receiptText(id: string) { return this.request<string>("GET", `/orders/${id}/receipt`, undefined, { raw: true }); }
  printOrder(id: string, kind: "receipt" | "kitchen" = "receipt") { return this.request<{ job_id: string }>("POST", `/orders/${id}/print?kind=${kind}`); }
  sync(ops: SyncOp[]) { return this.request<{ results: SyncResult[] }>("POST", "/sync", { ops }); }

  // ---- shifts ----
  currentShift(branch: string) { return this.request<{ shift: Shift | null }>("GET", `/branches/${branch}/shifts/current`); }
  openShift(branch: string, opening_float_cents: number) { return this.request<Shift>("POST", `/branches/${branch}/shifts`, { opening_float_cents }); }
  shiftSummary(id: string) { return this.request<ShiftSummary>("GET", `/shifts/${id}/summary`); }
  closeShift(id: string, counted_cash_cents: number, note = "") { return this.request<ShiftSummary>("POST", `/shifts/${id}/close`, { counted_cash_cents, note }); }
  shifts(branch: string) { return this.request<Shift[]>("GET", `/branches/${branch}/shifts`); }

  // ---- kds ----
  kds(branch: string, station?: string, includeReady = false) {
    const p = new URLSearchParams(); if (station) p.set("station", station); if (includeReady) p.set("include_ready", "true");
    return this.request<Ticket[]>("GET", `/branches/${branch}/kds?${p}`);
  }
  /** WebSocket URL for live branch events. Token is passed as a query param (browsers cannot set WS headers). */
  wsUrl(branch: string): string {
    const t = this.tokens.get();
    const base = (this.baseUrl || location.origin).replace(/^http/, "ws");
    return `${base}/v1/branches/${branch}/ws?access_token=${encodeURIComponent(t?.access_token ?? "")}`;
  }

  // ---- reports / inventory ----
  sales(q: { from?: string; to?: string; branch_id?: string } = {}) {
    return this.request<SalesRow[]>("GET", `/reports/sales?${new URLSearchParams(q as Record<string, string>)}`);
  }
  topItems(q: { from?: string; to?: string; branch_id?: string } = {}) {
    return this.request<{ name: string; qty: number; revenue_cents: number }[]>("GET", `/reports/top-items?${new URLSearchParams(q as Record<string, string>)}`);
  }
  async downloadCsv(kind: "sales" | "ledger", q: { from?: string; to?: string; branch_id?: string } = {}) {
    const text = await this.request<string>("GET", `/reports/${kind}?${new URLSearchParams({ ...(q as Record<string, string>), format: "csv" })}`, undefined, { raw: true });
    const url = URL.createObjectURL(new Blob([text], { type: "text/csv" }));
    const a = document.createElement("a"); a.href = url; a.download = `${kind}.csv`; a.click(); URL.revokeObjectURL(url);
  }
  ingredients() { return this.request<Ingredient[]>("GET", "/inventory/ingredients"); }
  createIngredient(b: { name: string; unit: string; cost_per_unit_cents: number; reorder_level: number }) { return this.request<Ingredient>("POST", "/inventory/ingredients", b); }
  setRecipe(item: string, lines: { ingredient_id: string; qty: number }[]) { return this.request("PUT", `/menu/items/${item}/recipe`, { lines }); }
  recipe(item: string) { return this.request<{ ingredient_id: string; qty: number }[]>("GET", `/menu/items/${item}/recipe`); }
  stock(branch: string) { return this.request<StockRow[]>("GET", `/branches/${branch}/stock`); }
  adjustStock(branch: string, b: { ingredient_id: string; type: "purchase" | "wastage" | "adjustment"; qty_delta: number; note?: string }) { return this.request("POST", `/branches/${branch}/stock/adjust`, b); }

  // ---- admin ----
  adminMerchants(status = "") { return this.request<AdminMerchant[]>("GET", `/admin/merchants?status=${status}`); }
  adminSetStatus(id: string, status: "active" | "suspended", reason = "") { return this.request("POST", `/admin/merchants/${id}/status`, { status, reason }); }
  adminSetPlan(id: string, plan_code: string) { return this.request("POST", `/admin/merchants/${id}/plan`, { plan_code }); }
  adminPlans() { return this.request<{ code: string; name: string; monthly_price_cents: number; max_branches: number; modules: string[] }[]>("GET", "/admin/plans"); }
  adminAudit() { return this.request<(AuditEntry & { merchant_id?: string })[]>("GET", "/admin/audit"); }
}

/** Customer-facing client: same transport, separate token storage and /customer auth endpoints. */
export class CustomerApi extends Api {
  async customerSignup(b: { email?: string; phone?: string; name: string; password: string }) {
    const r = await this.request<{ profile: CustomerProfile; tokens: Tokens }>("POST", "/customer/auth/signup", b, { retryAuth: false });
    this.tokens.set(r.tokens);
    return r.profile;
  }
  async customerLogin(identifier: string, password: string) {
    const r = await this.request<{ profile: CustomerProfile; tokens: Tokens }>("POST", "/customer/auth/login", { identifier, password }, { retryAuth: false });
    this.tokens.set(r.tokens);
    return r.profile;
  }
  customerMe() { return this.request<CustomerProfile>("GET", "/customer/me"); }
  /** Rotates the CUSTOMER refresh token (staff refresh endpoint would reject it). */
  refresh(): Promise<boolean> {
    return (this as any)._customerRefresh ??= (async () => {
      const t = this.tokens.get();
      if (!t) return false;
      try {
        const n = await this.request<Tokens>("POST", "/customer/auth/refresh", { refresh_token: t.refresh_token }, { retryAuth: false });
        this.tokens.set(n);
        return true;
      } catch (e) {
        if (e instanceof ApiError && !e.isNetwork && e.status < 500) this.tokens.set(null);
        return false;
      } finally { setTimeout(() => ((this as any)._customerRefresh = null), 0); }
    })();
  }
  logoutCustomer() { this.tokens.set(null); }
}
export interface CustomerProfile { id: string; email?: string; phone?: string; name: string; locale: string }
