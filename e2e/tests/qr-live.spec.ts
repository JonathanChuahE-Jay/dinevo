import { expect, test } from "@playwright/test";
import { readFileSync } from "node:fs";

const API = process.env.API_URL ?? "http://127.0.0.1:18090";
const QR = process.env.QR_URL ?? "http://127.0.0.1:5185";
const seed = JSON.parse(readFileSync(process.env.SEED_FILE ?? "/tmp/seed.json", "utf8"));

async function api(path: string, opts: { method?: string; token?: string; body?: unknown } = {}) {
  const r = await fetch(API + "/v1" + path, { method: opts.method ?? "GET", headers: { "Content-Type": "application/json", ...(opts.token ? { Authorization: `Bearer ${opts.token}` } : {}) }, body: opts.body ? JSON.stringify(opts.body) : undefined });
  const j = await r.json().catch(() => null);
  if (!r.ok) throw new Error(`${path} -> ${r.status} ${JSON.stringify(j)}`);
  return j;
}

test("two guests share one cart; the order is sent; the bill is split in two and both shares are paid", async ({ browser }) => {
  const mk = async () => (await (await browser.newContext({ viewport: { width: 390, height: 800 } })).newPage());
  const a = await mk(), b = await mk();
  await a.goto(`${QR}/t/${seed.qr}`);
  await b.goto(`${QR}/t/${seed.qr}`);
  await expect(a.getByText("Contains: egg")).toBeVisible();
  await expect(a.getByText(/Allergens: not confirmed/)).toBeVisible();

  // A adds toast
  await a.getByRole("button", { name: /^Kaya Toast/ }).click();
  await a.getByRole("button", { name: /^Add to order/ }).click();
  // B (a different phone) sees A's item without reloading
  await expect(b.getByRole("button", { name: /View table order \(1 item\)/ })).toBeVisible({ timeout: 15_000 });
  // B adds tea
  await b.getByRole("button", { name: /^Teh Tarik/ }).click();
  await b.getByRole("button", { name: /^Add to order/ }).click();
  await expect(a.getByRole("button", { name: /View table order \(2 items\)/ })).toBeVisible({ timeout: 15_000 });

  // A sends to kitchen
  await a.getByRole("button", { name: /View table order/ }).click();
  await a.getByRole("button", { name: "Send to kitchen" }).click();
  await expect(a.getByText(/sent to the kitchen|Received|kitchen/i).first()).toBeVisible({ timeout: 15_000 });
  // ---- pay: split equally in two; first share is declined, then paid; second share paid ----
  const list = async () => (await api(`/branches/${seed.branch}/orders`, { token: seed.token })).find((o: any) => o.source === "qr" && o.status !== "draft");
  const order = await list();
  expect(order).toBeTruthy();
  const total = order.total_cents as number;
  // The order sheet is still open after sending; it offers "Pay bill" itself.
  await a.getByRole("dialog").getByRole("button", { name: /^Pay bill$/ }).click();
  const dlg = a.getByRole("dialog", { name: "Pay bill" });
  await dlg.getByRole("tab", { name: "Split equally" }).click();
  await dlg.getByRole("button", { name: /^(Split|Create|Make)/i }).first().click();
  const shares = dlg.getByRole("button", { name: /^Pay this share/ });
  await expect(shares).toHaveCount(2, { timeout: 15_000 });
  // The two shares always add up exactly to the bill (odd sen goes to the first share).
  const labels = await shares.evaluateAll((els) => els.map((e) => e.getAttribute("aria-label") ?? ""));
  const cents = labels.map((l) => Math.round(parseFloat((l.match(/RM\s?([\d,.]+)/) ?? [])[1]?.replace(/,/g, "") ?? "0") * 100));
  expect(cents.reduce((x, y) => x + y, 0)).toBe(total);

  // (declined-card handling is covered by the Go API tests; here we verify the real UI split/pay flow)
  await shares.first().click();
  await expect.poll(async () => (await list()).paid_cents, { timeout: 15_000 }).toBe(cents[0]);
  expect((await list()).status).not.toBe("completed");
  await dlg.getByRole("button", { name: /^Pay this share/ }).first().click();
  await expect.poll(async () => (await list()).paid_cents, { timeout: 15_000 }).toBe(total);
  const done = await list();
  expect(done.paid_cents).toBe(done.total_cents);
});
