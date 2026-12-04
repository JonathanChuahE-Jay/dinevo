import { expect, test, type Page } from "@playwright/test";
import { readFileSync } from "node:fs";

// Opens every merchant-portal section for a merchant that HAS all add-ons and checks that each page renders
// real content (no crash, no raw error banner). Uses the restaurant created by /tmp/seed2.mjs.
const MERCHANT = process.env.MERCHANT_URL ?? "http://127.0.0.1:5183";
const seed = JSON.parse(readFileSync(process.env.SEED2_FILE ?? "/tmp/seed2.json", "utf8"));
const email = `o-${seed.s}@cust.test`;

const PAGES: [string, RegExp][] = [
  ["setup", /Branch settings/], ["menu", /Menu/], ["staff", /Add staff/], ["stock", /Ingredients/], ["reports", /Net sales/],
  ["profile", /Marketplace profile/], ["loyalty", /Programme rules/], ["campaigns", /New campaign/], ["inbox", /Inbox/],
  ["bookings", /Queue \(live\)/], ["insights", /Ask your data/], ["website", /Custom domain/],
  ["gift", /Gift cards/], ["subs", /Meal subscriptions/], ["surplus", /Surplus food/], ["catering", /Catering & events/],
  ["jobs", /Recruitment/], ["buy", /Suppliers & equipment/], ["billing", /Your plan/], ["einvoice", /e-Invoice/], ["integrations", /API keys/], ["audit", /Audit log/],
];

async function login(page: Page) {
  await page.goto(MERCHANT);
  await page.getByLabel("Email").fill(email);
  await page.getByLabel("Password").fill("password123");
  await page.getByRole("button", { name: "Log in" }).click();
  await expect(page.getByRole("navigation", { name: "Sections" })).toBeVisible();
}

test("every merchant portal section renders for a merchant with all add-ons", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(String(e)));
  await login(page);
  for (const [id, re] of PAGES) {
    await page.evaluate((h) => { location.hash = h; }, id);
    await expect(page.locator("main.page")).toContainText(re, { timeout: 15_000 });
    const banner = await page.locator("main.page .banner.error").allInnerTexts();
    expect(banner, `${id} shows an error banner`).toEqual([]);
  }
  expect(errors).toEqual([]);
});

test("a merchant WITHOUT the add-on sees a friendly 'not in your plan' notice, not a crash", async ({ page }) => {
  const s = Date.now().toString(36);
  const e2 = `bare-${s}@cust.test`;
  const api = async (path: string, body?: unknown, token?: string) => (await fetch(`${process.env.API_URL ?? "http://127.0.0.1:18090"}/v1${path}`, { method: body ? "POST" : "GET", headers: { "Content-Type": "application/json", ...(token ? { Authorization: `Bearer ${token}` } : {}) }, body: body ? JSON.stringify(body) : undefined })).json();
  await api("/auth/signup", { merchant_name: `Bare ${s}`, owner_name: "B", email: e2, password: "password123" });
  await page.goto(MERCHANT);
  await page.getByLabel("Email").fill(e2);
  await page.getByLabel("Password").fill("password123");
  await page.getByRole("button", { name: "Log in" }).click();
  await page.evaluate(() => { location.hash = "gift"; });
  await expect(page.locator("main.page")).toContainText(/Not included in your plan/, { timeout: 15_000 });
  await page.evaluate(() => { location.hash = "insights"; });
  await expect(page.locator("main.page")).toContainText(/Not included in your plan/, { timeout: 15_000 });
});
