// First run: no account exists yet, so the web page offers "Create account"
// on its Log in page (docs/auth.md). This creates the first account through
// the page, logs in, and saves the session for the other tests
// (fixtures.ts registers one account per test with it).
import { mkdirSync } from "node:fs";
import path from "node:path";
import { test as setup, expect } from "@playwright/test";
import { ownerPassword, ownerStatePath } from "../env";

setup("create the first account through the web page", async ({ page, request }) => {
  // Before any account exists, /api/auth/me says setup is required.
  const me = await request.get("/api/auth/me");
  expect(me.status()).toBe(401);
  expect((await me.json()).code).toBe("setup_required");

  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Log in" })).toBeVisible();
  await page.getByRole("link", { name: "Create account" }).click();
  await expect(page).toHaveURL(/\/register$/);
  await expect(page.locator("#login-title")).toContainText(/create/i);

  // The password rules are a live checklist (issue #150).
  const username = page.getByRole("textbox", { name: "Username" });
  const password = page.getByRole("textbox", { name: "Password" });
  await username.fill("Owner");
  await password.fill("short");
  await expect(page.locator('#password-rules li[data-rule="min"]')).toBeVisible();
  await password.fill(ownerPassword);
  await page.getByRole("textbox", { name: /Display name/ }).fill("Owner Person");
  await page.getByRole("button", { name: "Create account" }).click();

  // Creating the account does not log in (#165): the page goes to Log in
  // with the new (lowercased) username filled in.
  await expect(page.getByRole("heading", { name: "Log in" })).toBeVisible();
  await expect(page.locator("#login-notice")).toContainText("Account created");
  await expect(username).toHaveValue("owner");
  await password.fill(ownerPassword);
  await page.getByRole("button", { name: "Log in" }).click();

  const signedIn = page.locator("#user-name");
  await expect(signedIn).toHaveText("Owner Person");
  await expect(page.getByRole("navigation", { name: "Sections" })).toBeVisible();

  // Capital letters in the username were turned into lowercase.
  const user = await (await page.request.get("/api/auth/me")).json();
  expect(user.username).toBe("owner");

  // Registration is now closed to anyone who is not logged in.
  const closed = await request.post("/api/auth/register", { data: { username: "intruder", password: "intruder-pass-1" } });
  expect(closed.status()).toBe(403);
  expect((await closed.json()).code).toBe("registration_closed");

  mkdirSync(path.dirname(ownerStatePath), { recursive: true });
  await page.context().storageState({ path: ownerStatePath });
});
