import { expect, test } from "@playwright/test";
import { readFileSync } from "node:fs";

const API = process.env.API_URL ?? "http://127.0.0.1:18090";
const APP = process.env.CUSTOMER_URL ?? "http://127.0.0.1:5186";
const seed = JSON.parse(readFileSync(process.env.SEED2_FILE ?? "/tmp/seed2.json", "utf8"));
const email = `diner-${Date.now().toString(36)}@guest.test`;

test("diner discovers a restaurant, sees honest allergen verdicts and manages privacy", async ({ page }) => {
  await page.goto(APP);
  await page.getByRole("searchbox").fill("nasi");
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page.getByText(seed.name).first()).toBeVisible({ timeout: 15_000 });
  await page.getByText(seed.name).first().click();
  await expect(page.getByText("Mystery Curry").first()).toBeVisible();

  // No allergy profile yet: the app invites the diner to add one instead of guessing.
  await expect(page.getByText(/Add your allergies/i)).toBeVisible();

  // Declare an egg allergy; the menu now shows verdicts from the RESTAURANT's confirmed data.
  await page.goto(APP + "/#/profile");
  await page.getByRole("button", { name: "Egg" }).click();
  await page.goto(APP + `/#/restaurant/${seed.branch}`);
  await expect(page.getByText(/contains/i).first()).toBeVisible({ timeout: 15_000 }); // Nasi Lemak declares egg
  await expect(page.getByText(/not confirmed/i).first()).toBeVisible();              // Mystery Curry is unknown
  await expect(page.getByText(/declares none of your allergens/i).first()).toBeVisible(); // Teh Tarik
  expect((await page.locator("body").innerText()).toLowerCase()).not.toMatch(/\bsafe\b/); // never "safe"

  // Sign up from the Me tab.
  await page.goto(APP + "/#/me");
  await page.getByRole("button", { name: "Log in or sign up" }).click();
  await page.getByRole("button", { name: /Create an account/ }).click();
  await page.getByLabel("Your name").fill("Dina Diner");
  await page.getByLabel(/Email or phone number/).fill(email);
  await page.getByLabel("Password").fill("password123");
  await page.getByRole("button", { name: "Sign up", exact: true }).click();
  await expect(page.getByText("Dina Diner")).toBeVisible({ timeout: 15_000 });

  // Privacy: marketing is OFF by default; turning it on is stored on the server.
  await page.goto(APP + "/#/privacy");
  const offers = page.locator(".card", { hasText: "Offers & promotions" }).getByLabel("Email");
  await expect(offers).not.toBeChecked();
  await offers.check();
  await expect(page.getByText("Turned on")).toBeVisible();
  const login = await (await fetch(API + "/v1/customer/auth/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ identifier: email, password: "password123" }) })).json();
  const consents = await (await fetch(API + "/v1/customer/consents", { headers: { Authorization: `Bearer ${login.tokens.access_token}` } })).json();
  expect(consents.some((c: any) => c.channel === "email" && c.purpose === "marketing" && c.granted === true)).toBe(true);
});
