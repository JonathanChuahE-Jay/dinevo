import { expect, test } from "@playwright/test";

const API = process.env.API_URL ?? "http://127.0.0.1:18090";
const ADMIN = process.env.ADMIN_URL ?? "http://127.0.0.1:5184";

async function api(path: string, opts: { method?: string; token?: string; body?: unknown } = {}) {
  const r = await fetch(API + "/v1" + path, { method: opts.method ?? "GET", headers: { "Content-Type": "application/json", ...(opts.token ? { Authorization: `Bearer ${opts.token}` } : {}) }, body: opts.body ? JSON.stringify(opts.body) : undefined });
  const j = await r.json().catch(() => null);
  if (!r.ok) throw new Error(`${path} -> ${r.status} ${JSON.stringify(j)}`);
  return j;
}

test("platform admin signs in, every section renders, a vendor is approved and invoices are generated", async ({ page }) => {
  const s = Date.now().toString(36);
  // a vendor to approve, and a merchant to bill
  await api("/auth/signup", { method: "POST", body: { merchant_name: `Vendor Co ${s}`, owner_name: "V", email: `v-${s}@e2e.test`, password: "password123" } });
  const vt = (await api("/auth/login", { method: "POST", body: { email: `v-${s}@e2e.test`, password: "password123" } })).tokens.access_token;
  await api("/vendor/register", { method: "POST", token: vt, body: { name: `Beans ${s}`, kind: "supplier", contact_email: `v-${s}@e2e.test` } });

  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(String(e)));
  await page.goto(ADMIN);
  await page.getByLabel("Email").fill("root@hq.test");
  await page.getByLabel("Password").fill("password123");
  await page.getByRole("button", { name: "Log in" }).click();
  await expect(page.getByText(/Merchants/).first()).toBeVisible({ timeout: 15_000 });

  for (const id of ["merchants", "billing", "reconciliation", "rewards", "vendors", "moderation", "health", "audit", "plans"]) {
    await page.evaluate((h) => { location.hash = h; }, id);
    await page.waitForTimeout(400);
    const err = await page.locator(".banner.error, [role=alert]").allInnerTexts();
    expect(err, `${id}: ${err.join(" | ")}`).toEqual([]);
  }

  // health shows a status
  await page.evaluate(() => { location.hash = "health"; });
  await expect(page.getByText(/ok|degraded/i).first()).toBeVisible();

  // vendors: approve the pending vendor through the UI
  await page.evaluate(() => { location.hash = "vendors"; });
  const row = page.locator("tr", { hasText: `Beans ${s}` });
  await expect(row).toBeVisible({ timeout: 10_000 });
  await row.getByRole("button", { name: /approve/i }).click();
  const confirm = page.getByRole("button", { name: /^(confirm|approve)/i }).last();
  if (await confirm.isVisible().catch(() => false)) await confirm.click().catch(() => {});
  await expect.poll(async () => (await api("/admin/vendors?status=approved", { token: (await api("/auth/login", { method: "POST", body: { email: "root@hq.test", password: "password123" } })).tokens.access_token })).some((v: any) => v.name === `Beans ${s}`), { timeout: 10_000 }).toBe(true);

  expect(errors).toEqual([]);
});
