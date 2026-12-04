import { expect, test } from "@playwright/test";
const URL = process.env.LANDING_URL ?? "http://127.0.0.1:5180";
for (const width of [390, 1440]) {
  test(`landing interactions and layout at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const errors: string[] = []; page.on("pageerror", e => errors.push(e.message));
    await page.goto(URL);
    await expect(page.getByRole("heading", { level: 1 })).toContainText("Good food.");
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.getByRole("button", { name: "Send to kitchen" }).click();
    await expect(page.getByText("Preparing order", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "Mark ready" }).click();
    await expect(page.getByText("Ready for collection", { exact: true })).toBeVisible();
    await page.getByRole("tab", { name: "Kitchen" }).click();
    await expect(page.getByRole("tabpanel", { name: "Kitchen" })).toBeVisible();
    await page.getByRole("tab", { name: "Kitchen" }).press("ArrowRight");
    await expect(page.getByRole("tab", { name: "Growth" })).toHaveAttribute("aria-selected", "true");
    const question = page.locator("summary").first(); await question.click();
    await expect(page.locator("details").first()).toHaveAttribute("open", "");
    if (width === 390) {
      await page.getByRole("button", { name: "Open navigation" }).click();
      await expect(page.getByRole("navigation", { name: "Mobile navigation" })).toBeVisible();
      await page.getByRole("button", { name: "Close navigation" }).press("Escape");
      await expect(page.getByRole("button", { name: "Open navigation" })).toHaveAttribute("aria-expanded", "false");
    }
    await page.screenshot({ path: `/tmp/dinevo-landing-${width}.png`, fullPage: true });
    expect(errors).toEqual([]);
  });
}
