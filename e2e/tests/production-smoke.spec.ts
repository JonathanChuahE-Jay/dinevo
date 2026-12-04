import { expect, test } from "@playwright/test";
// Read-only public-site checks, selected explicitly by filename. No live data mutations.
if (process.env.PRODUCTION_SMOKE === "1") test("production sites serve the refreshed public interfaces", async ({ page }) => {
  const sites: [string, string][] = [
    ["dinevo-home", "Good food."], ["dinevo", "Discover"],
    ["dinevo-merchant", "Merchant Portal"], ["dinevo-pos", "POS"],
    ["dinevo-kds", "Kitchen"], ["dinevo-admin", "Super Admin"],
  ];
  const errors: string[] = []; page.on("pageerror", e => errors.push(e.message));
  for (const [host, text] of sites) {
    const response = await page.goto(`https://${host}.devcraft.my`);
    expect(response?.status(), host).toBe(200);
    await expect(page.locator("body")).toContainText(text);
    await expect(page.locator("svg").first()).toBeVisible();
  }
  expect(errors).toEqual([]);
});
