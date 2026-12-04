import { expect, test } from "@playwright/test";
test("staff logins and customer navigation fit a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  for (const port of [5171, 5172, 5173, 5174, 5176]) {
    await page.goto(`http://127.0.0.1:${port}`);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `overflow on ${port}`).toBe(true);
    await expect(page.locator("svg").first()).toBeVisible();
  }
});
test("KDS logout confirmation has readable text, keyboard dismissal and focus restoration", async ({ page }) => {
  const stamp = Date.now();
  const api = process.env.API_URL ?? "http://127.0.0.1:18080";
  await page.request.post(`${api}/v1/auth/signup`, { data: { merchant_name: `Interface ${stamp}`, owner_name: "Test owner", email: `interface-${stamp}@e2e.test`, password: "password123" } });
  await page.goto("http://127.0.0.1:5172");
  await page.getByRole("button", { name: "Email login" }).click();
  await page.getByLabel("Email").fill(`interface-${stamp}@e2e.test`);
  await page.getByLabel("Password").fill("password123");
  await page.getByRole("button", { name: "Log in", exact: true }).click();
  const logout = page.getByRole("button", { name: "Log out", exact: true });
  await logout.click();
  const dialog = page.getByRole("dialog", { name: "Log out of Dinevo?" });
  await expect(dialog).toBeVisible();
  expect(await dialog.evaluate(el => getComputedStyle(el).color)).toBe("rgb(25, 55, 47)");
  await page.keyboard.press("Escape");
  await expect(dialog).not.toBeVisible();
  await expect(logout).toBeFocused();
  await logout.click();
  await page.getByRole("button", { name: "Confirm log out", exact: true }).click();
  await expect(page.getByRole("button", { name: "Log in", exact: true })).toBeVisible();
});
