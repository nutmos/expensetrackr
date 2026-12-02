import { defineConfig, devices } from "@playwright/test";
import { baseURL, resultsDir } from "./env";

// End-to-end tests: the real server binary on a fresh Postgres schema
// (global-setup.ts), driven through the web page in Chromium.
// Run with `make e2e` from the repo root; docs/development.md has details.
export default defineConfig({
  testDir: "./tests",
  outputDir: resultsDir,
  globalSetup: "./global-setup.ts",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: process.env.CI ? 2 : undefined,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }], ["github"]] : [["list"]],
  timeout: 30_000,
  expect: { timeout: 5_000 },
  use: {
    baseURL,
    // Fixed so dates, times and number formats on the page are predictable.
    locale: "en-US",
    timezoneId: "UTC",
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  projects: [
    // Creates the first account through the web page (first run); every
    // other test then registers its own account with that session.
    { name: "first-run", testMatch: /first-run\.setup\.ts/ },
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
      dependencies: ["first-run"],
    },
    {
      // The narrow-screen layout (issue #171), smoke tests only.
      name: "mobile",
      use: { ...devices["Pixel 7"] },
      dependencies: ["first-run"],
      grep: /@mobile/,
    },
  ],
});
