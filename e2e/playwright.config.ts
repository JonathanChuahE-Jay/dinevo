import { defineConfig } from "@playwright/test";

// Expects the stack to be running (see e2e/README.md): API on API_URL, apps on their dev ports.
export default defineConfig({
  testDir: "./tests",
  timeout: 90_000,
  workers: 1, // tests share one database
  retries: 0,
  reporter: [["list"]],
  use: {
    headless: true,
    launchOptions: { executablePath: process.env.CHROME_PATH || "/usr/bin/google-chrome", args: ["--no-sandbox"] },
    trace: "retain-on-failure",
  },
});
