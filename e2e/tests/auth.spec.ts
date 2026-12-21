import { test, expect, registerAccount } from "./fixtures";

test.describe("login and logout", () => {
  test("log in through the page, reload and stay signed in, then log out", async ({ page, playwright, baseURL }) => {
    const account = await registerAccount(playwright, baseURL!, "Alice Example");

    await page.goto("/balances");
    // Signed out: the page shows only the Log in card and remembers where we were going.
    await expect(page.getByRole("heading", { name: "Log in" })).toBeVisible();
    await expect(page.getByRole("navigation", { name: "Sections" })).toBeHidden();
    // Registration is closed once an account exists.
    await expect(page.getByRole("link", { name: "Create account" })).toBeHidden();

    await page.getByRole("textbox", { name: "Username" }).fill(account.username);
    await page.getByRole("textbox", { name: "Password" }).fill(account.password);
    await page.getByRole("button", { name: "Log in" }).click();

    await expect(page.locator("#user-name")).toHaveText("Alice Example");
    await expect(page).toHaveURL(/\/balances$/);
    await expect(page.getByRole("heading", { name: "Balances" })).toBeVisible();

    // The session cookie survives a reload.
    await page.reload();
    await expect(page.locator("#user-name")).toHaveText("Alice Example");

    await page.getByRole("button", { name: "Log out" }).click();
    await expect(page.getByRole("heading", { name: "Log in" })).toBeVisible();
    await expect(page.locator("#user-bar")).toBeHidden();
    expect((await page.request.get("/api/auth/me")).status()).toBe(401);

    // Signed out, the API refuses data requests.
    const res = await page.request.get("/api/balances");
    expect(res.status()).toBe(401);
  });

  test("a wrong password shows an error and does not log in", async ({ page, playwright, baseURL }) => {
    const account = await registerAccount(playwright, baseURL!);

    await page.goto("/login");
    await page.getByRole("textbox", { name: "Username" }).fill(account.username);
    await page.getByRole("textbox", { name: "Password" }).fill("not-the-password");
    await page.getByRole("button", { name: "Log in" }).click();

    await expect(page.locator("#login-error")).toHaveText("invalid username or password");
    await expect(page.getByRole("textbox", { name: "Password" })).toHaveValue("");
    await expect(page.locator("#user-bar")).toBeHidden();
  });

  test("each account sees only its own data", async ({ page, api, playwright, baseURL, browser }) => {
    const mine = await api.createBalance({ name: "Alice's wallet" });

    // A second account, in its own browser context.
    const other = await registerAccount(playwright, baseURL!, "Bob Example");
    const ctx = await browser.newContext({ baseURL });
    try {
      const bob = await ctx.newPage();
      await bob.goto("/login");
      await bob.getByRole("textbox", { name: "Username" }).fill(other.username);
      await bob.getByRole("textbox", { name: "Password" }).fill(other.password);
      await bob.getByRole("button", { name: "Log in" }).click();
      await expect(bob.locator("#user-name")).toHaveText("Bob Example");

      await bob.goto("/balances");
      await expect(bob.locator("#b-list-status")).toContainText("No balances to show");
      await expect(bob.getByText("Alice's wallet")).toHaveCount(0);

      // Another user's balance is not found, even by its uid.
      expect((await bob.request.get(`/api/balances/${mine.uid}`)).status()).toBe(404);
      await bob.goto(`/balances/${mine.uid}`);
      await expect(bob.locator("#bd-status")).toContainText("does not exist");
    } finally {
      await ctx.close();
    }

    await page.goto("/balances");
    await expect(page.getByRole("link", { name: "Alice's wallet" })).toBeVisible();
  });
});
