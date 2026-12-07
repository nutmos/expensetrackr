import { test, expect, choose, rowWith } from "./fixtures";

test.describe("settings", () => {
  test("the base currency becomes the default for new balances", async ({ page, account: _ }) => {
    await page.goto("/settings");
    // Wait for the saved preference (the default) to load before changing it.
    await expect(page.locator("#cb-s-base-currency-input")).toHaveValue(/USD/);
    await choose(page.locator("#cb-s-base-currency-input"), "JPY", /JPY/);
    await page.getByRole("button", { name: "Save settings" }).click();
    await expect(page.locator("#s-form-status")).toHaveText("Settings saved.");

    const prefs = await (await page.request.get("/api/auth/me")).json();
    const res = await page.request.get(`/api/users/${prefs.uid}/preferences`);
    expect((await res.json()).base_currency).toBe("JPY");

    await page.goto("/balances/new");
    await expect(page.locator("#b-currency")).toHaveValue("JPY");
  });

  test("the currencies you use limit the currency pickers", async ({ page, account: _ }) => {
    await page.goto("/settings");
    await expect(page.locator("#cb-s-base-currency-input")).toHaveValue(/USD/);
    const add = page.locator("#cb-s-add-currency-input");
    for (const code of ["THB", "SGD", "THB"]) { // a repeat is ignored
      await add.click();
      await add.fill(code);
      await page.getByRole("option", { name: new RegExp(code) }).first().click();
      await expect(add).toHaveValue(""); // ready for the next one
    }
    const chips = page.locator("#s-currencies li");
    await expect(chips).toHaveText([/SGD/, /THB/]);
    await page.getByRole("button", { name: "Save settings" }).click();
    await expect(page.locator("#s-form-status")).toHaveText("Settings saved.");
    const me = await (await page.request.get("/api/auth/me")).json();
    expect(me.preferences.currencies).toEqual(["SGD", "THB"]);

    // The balance form offers only those and the base currency (USD).
    await page.goto("/balances/new");
    await expect(page.locator("#b-currency")).toHaveValue("USD");
    const offered = await page.locator("#b-currency option").evaluateAll((os) => os.map((o) => (o as HTMLOptionElement).value).filter(Boolean));
    expect(offered).toEqual(["SGD", "THB", "USD"]);

    // Removing every currency offers all of them again.
    await page.goto("/settings");
    await expect(chips).toHaveCount(2);
    await page.getByRole("button", { name: "Remove SGD" }).click();
    await page.getByRole("button", { name: "Remove THB" }).click();
    await page.getByRole("button", { name: "Save settings" }).click();
    await expect(page.locator("#s-form-status")).toHaveText("Settings saved.");
    await page.goto("/balances/new");
    await expect(page.locator("#b-currency")).toHaveValue("USD");
    expect(await page.locator("#b-currency option").count()).toBeGreaterThan(100);
  });

  test("change the password, then log in with the new one", async ({ page, account }) => {
    await page.goto("/settings");
    await page.getByLabel("Current password").fill(account.password);
    await page.getByRole("textbox", { name: /^New password/ }).fill("brand-new-password-9");
    await page.getByLabel("Repeat new password").fill("brand-new-password-9");
    await page.getByRole("button", { name: "Change password" }).click();
    await expect(page.locator("#p-form-status")).toHaveText("Password changed. Other devices were logged out.");

    await page.getByRole("button", { name: "Log out" }).click();
    await page.getByRole("textbox", { name: "Username" }).fill(account.username);
    await page.getByRole("textbox", { name: "Password" }).fill(account.password);
    await page.getByRole("button", { name: "Log in" }).click();
    await expect(page.locator("#login-error")).toBeVisible();

    await page.getByRole("textbox", { name: "Password" }).fill("brand-new-password-9");
    await page.getByRole("button", { name: "Log in" }).click();
    await expect(page.locator("#user-name")).toBeVisible();
  });

  test("create an API token, use it, then revoke it", async ({ page, api, playwright, baseURL }) => {
    await api.createBalance({ name: "Token-visible account" });

    await page.goto("/settings");
    await page.getByRole("textbox", { name: "Name" }).fill("e2e script");
    await page.getByRole("button", { name: "Create token" }).click();

    const secret = page.locator("#t-new-value");
    await expect(secret).toHaveValue(/^ext_/);
    const token = await secret.inputValue();
    await expect(rowWith(page.locator("#token-table"), "e2e script")).toBeVisible();

    // The token works without any cookie, read-only by default.
    const client = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${token}` } });
    try {
      const list = await client.get("/api/balances");
      expect(list.status()).toBe(200);
      expect(JSON.stringify(await list.json())).toContain("Token-visible account");
      const write = await client.post("/api/categories", { data: { name: "Nope", type: "expense" } });
      expect(write.status()).toBe(403);

      page.once("dialog", (d) => void d.accept());
      await rowWith(page.locator("#token-table"), "e2e script").getByRole("button", { name: /Revoke/ }).click();
      await expect(rowWith(page.locator("#token-table"), "e2e script")).toHaveCount(0);
      expect((await client.get("/api/balances")).status()).toBe(401);
    } finally {
      await client.dispose();
    }
  });
});
