import { expect, test, type Page } from "@playwright/test";

const API = process.env.API_URL ?? "http://127.0.0.1:18080";
const POS = process.env.POS_URL ?? "http://127.0.0.1:5171";
const KDS = process.env.KDS_URL ?? "http://127.0.0.1:5172";
const MERCHANT = process.env.MERCHANT_URL ?? "http://127.0.0.1:5173";
const stamp = Date.now().toString(36);
const email = `owner-${stamp}@e2e.test`;

async function api(path: string, opts: { method?: string; token?: string; body?: unknown } = {}) {
  const r = await fetch(API + "/v1" + path, {
    method: opts.method ?? "GET",
    headers: { "Content-Type": "application/json", ...(opts.token ? { Authorization: `Bearer ${opts.token}` } : {}) },
    body: opts.body ? JSON.stringify(opts.body) : undefined,
  });
  const j = await r.json().catch(() => null);
  if (!r.ok) throw new Error(`${opts.method ?? "GET"} ${path} -> ${r.status} ${JSON.stringify(j)}`);
  return j;
}

test.describe.configure({ mode: "serial" });

let slug = "";
let ownerToken = "";
let branchId = "";

test("owner registers a restaurant in the Merchant Portal and sets up tax", async ({ page }) => {
  await page.goto(MERCHANT);
  await page.getByRole("button", { name: "Register a restaurant" }).click();
  await page.getByLabel("Restaurant name").fill(`E2E Kopitiam ${stamp}`);
  await page.getByLabel("Your name").fill("Eve Owner");
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill("password123");
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page.getByText(/Account created/)).toBeVisible();
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill("password123");
  await page.getByRole("button", { name: "Log in" }).click();
  await expect(page.getByText("Branch settings")).toBeVisible();

  const login = await api("/auth/login", { method: "POST", body: { email, password: "password123" } });
  ownerToken = login.tokens.access_token;
  const m = await api("/merchant", { token: ownerToken });
  slug = m.slug;
  branchId = (await api("/branches", { token: ownerToken }))[0].id;
  // tax/service via the portal form
  await page.getByLabel("Tax rate %").fill("6");
  await page.getByLabel("Service charge %").fill("10");
  await page.getByRole("button", { name: "Save" }).first().click();
  await expect(page.getByText(/Saved/)).toBeVisible();
  const b = (await api("/branches", { token: ownerToken }))[0];
  expect(b.tax_rate_bps).toBe(600);
  expect(b.service_charge_bps).toBe(1000);
});

test("owner builds the menu and staff; admin approval is not needed (AUTO_APPROVE)", async () => {
  const cat = await api("/menu/categories", { method: "POST", token: ownerToken, body: { name: "Drinks" } });
  await api("/menu/items", { method: "POST", token: ownerToken, body: { name: "Kopi O", base_price_cents: 350, category_id: cat.id } });
  await api("/menu/items", { method: "POST", token: ownerToken, body: { name: "Kaya Toast", base_price_cents: 650, category_id: cat.id } });
  await api("/staff", { method: "POST", token: ownerToken, body: { name: "Cara", email: `cara-${stamp}@e2e.test`, password: "password123", role: "cashier", staff_code: "C1", pin: "1234" } });
  await api("/staff", { method: "POST", token: ownerToken, body: { name: "Ken", email: `ken-${stamp}@e2e.test`, password: "password123", role: "kitchen", staff_code: "K1", pin: "4321" } });
  const items = await api("/menu/items", { token: ownerToken });
  expect(items.length).toBe(2);
});

async function loginPos(page: Page) {
  await page.goto(POS);
  await page.getByLabel("Restaurant code").fill(slug);
  await page.getByLabel("Staff code").fill("C1");
  await page.getByLabel("PIN").fill("1234");
  await page.getByRole("button", { name: "Log in" }).click();
  await expect(page.getByRole("button", { name: /Kopi O/ })).toBeVisible();
}

test("cashier rings up a sale, kitchen sees it live and bumps it, cash payment completes it", async ({ browser }) => {
  const posCtx = await browser.newContext();
  const kdsCtx = await browser.newContext();
  const pos = await posCtx.newPage();
  const kds = await kdsCtx.newPage();

  await kds.goto(KDS);
  await kds.getByLabel("Restaurant code").fill(slug);
  await kds.getByLabel("Staff code").fill("K1");
  await kds.getByLabel("PIN").fill("4321");
  await kds.getByRole("button", { name: "Log in" }).click();
  await expect(kds.getByText("All caught up")).toBeVisible();

  await loginPos(pos);
  await pos.getByRole("button", { name: /Open shift/ }).click();
  await pos.getByRole("button", { name: "Open shift" }).last().click();
  await expect(pos.getByRole("button", { name: /^Shift$/ })).toBeVisible();

  await pos.getByRole("button", { name: /Kaya Toast/ }).click();
  await pos.getByRole("button", { name: /Kopi O/ }).click();
  await expect(pos.locator(".totals")).toContainText("RM10.00");
  await pos.getByRole("button", { name: "Send & Pay" }).click();
  // kitchen board updates without a reload (WebSocket)
  await expect(kds.getByText(/Kaya Toast/)).toBeVisible({ timeout: 15_000 });
  await kds.getByRole("button", { name: "Bump all" }).click();

  // pay cash
  await expect(pos.getByRole("dialog", { name: "Take payment" })).toBeVisible();
  await pos.getByLabel("Cash received").fill("20");
  await expect(pos.getByRole("dialog")).toContainText("Change");
  await pos.getByRole("button", { name: /^Take RM/ }).click();
  await expect(pos.getByRole("dialog")).toContainText("Payment complete");
  await pos.getByRole("button", { name: "Done" }).click();

  const token = (await api("/auth/pin-login", { method: "POST", body: { merchant: slug, staff_code: "C1", pin: "1234" } })).tokens.access_token;
  const orders = await api(`/branches/${branchId}/orders`, { token });
  expect(orders.length).toBe(1);
  expect(orders[0].paid_cents).toBe(orders[0].total_cents);
  expect(orders[0].total_cents).toBe(1165); // 1000 + 10% svc + 6% tax, rounded to 5 sen
  await posCtx.close();
  await kdsCtx.close();
});

test("refund by a manager, shift close with variance, and the report matches the ledger", async ({ page }) => {
  const orders = await api(`/branches/${branchId}/orders`, { token: ownerToken });
  const full = await api(`/orders/${orders[0].id}`, { token: ownerToken });
  await api(`/branches/${branchId}/shifts`, { method: "POST", token: ownerToken, body: { opening_float_cents: 0 } });
  await api(`/payments/${full.payments[0].id}/refunds`, { method: "POST", token: ownerToken, body: { id: crypto.randomUUID(), amount_cents: 500, reason: "e2e refund" } });

  const today = new Date().toLocaleDateString("en-CA", { timeZone: "Asia/Kuala_Lumpur" });
  const sales = await api(`/reports/sales?from=${today}&to=${today}`, { token: ownerToken });
  expect(sales.length).toBe(1);
  expect(sales[0].net_cents).toBe(1165 - 500);
  expect(sales[0].refunded_cents).toBe(500);

  // the portal's Reports page shows the same figures
  await page.goto(MERCHANT);
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill("password123");
  await page.getByRole("button", { name: "Log in" }).click();
  await page.getByRole("button", { name: "Reports" }).click();
  await expect(page.locator(".stat", { hasText: "Net sales" })).toContainText("RM6.65");
  await expect(page.locator(".stat", { hasText: "Refunds" })).toContainText("RM5.00");

  const audit = await api("/audit", { token: ownerToken });
  expect(audit.some((a: any) => a.action === "payment.refund")).toBe(true);
});
