import { test, expect, choose, comboIn, rowWith } from "./fixtures";

test.describe("balances", () => {
  test("add a payment account and a credit card through the form", async ({ page, account: _ }) => {
    await page.goto("/balances");
    // No balances yet: no empty group headings (issue #285).
    await expect(page.locator("#b-list-status")).toContainText("No balances to show. Add one with “+ Add balance”");
    await expect(page.locator("#b-groups h3")).toHaveCount(0);

    await page.getByRole("link", { name: "+ Add balance" }).click();
    await expect(page).toHaveURL(/\/balances\/new$/);
    // No base currency chosen yet: the first balance's currency starts
    // unpicked, since it becomes the base currency (issue #277).
    await expect(page.locator("#b-currency-hint")).toBeVisible();
    await expect(page.locator("#b-currency")).toHaveValue("");
    await page.getByRole("textbox", { name: "Name" }).fill("Everyday account");
    await choose(comboIn(page.locator("#balance-form"), "Base currency"), "THB", /THB/);
    await page.getByRole("textbox", { name: /^Balance/ }).fill("1500.25");
    await page.getByRole("textbox", { name: /Description/ }).fill("Salary goes here");
    await page.getByRole("button", { name: "Save balance" }).click();

    // Back on the list, with a confirmation and the new row.
    await expect(page).toHaveURL(/\/balances$/);
    await expect(page.locator("#flash-balances")).toBeVisible();
    const row = rowWith(page.locator('table[data-type="payment_account"]'), "Everyday account");
    await expect(row).toContainText("THB");
    const me = await (await page.request.get("/api/auth/me")).json();
    expect(me.preferences.base_currency).toBe("THB");
    await expect(row).toContainText("1,500.25");
    // The description sits under the name; there is no Description column,
    // and groups without balances are left out (issue #285).
    await expect(row.locator("td").first()).toContainText("Salary goes here");
    await expect(page.locator("#b-groups th", { hasText: "Description" })).toHaveCount(0);
    await expect(page.locator("#b-groups h3")).toHaveText(["Payment accounts (1)"]);

    // A credit card shows debt, limit and available credit.
    await page.getByRole("link", { name: "+ Add balance" }).click();
    await page.getByRole("textbox", { name: "Name" }).fill("Travel card");
    await page.locator("#b-type").selectOption("credit_card");
    await choose(comboIn(page.locator("#balance-form"), "Base currency"), "THB", /THB/);
    await page.getByRole("textbox", { name: /^Debt/ }).fill("200");
    await page.getByRole("textbox", { name: /^Limit/ }).fill("1000");
    await page.getByRole("button", { name: "Save balance" }).click();

    const card = rowWith(page.locator('table[data-type="credit_card"]'), "Travel card");
    await expect(card).toContainText("200");
    await expect(card).toContainText("1,000");
    await expect(card).toContainText("800");

    // Totals per currency: assets 1,500.25, liabilities 200, net 1,300.25.
    const totals = rowWith(page.locator("#b-totals"), "THB");
    await expect(totals).toContainText("1,500.25");
    await expect(totals).toContainText("1,300.25");
  });

  test("a missing name is rejected next to the field", async ({ page, account: _ }) => {
    await page.goto("/balances/new");
    await choose(comboIn(page.locator("#balance-form"), "Base currency"), "USD", /USD/);
    await page.getByRole("button", { name: "Save balance" }).click();
    await expect(page.locator('#balance-form .err[data-for="name"]')).not.toBeEmpty();
    await expect(page).toHaveURL(/\/balances\/new$/);
  });

  test("editing the amount records a balance adjustment", async ({ page, api }) => {
    const b = await api.createBalance({ name: "Wallet", currency: "USD", balance: "100.00" });

    await page.goto("/balances");
    await rowWith(page, "Wallet").getByRole("button", { name: "Actions for Wallet" }).click();
    await page.getByRole("menu").getByRole("menuitem", { name: "Edit" }).click();
    await expect(page.getByRole("heading", { name: "Edit balance “Wallet”" })).toBeVisible();
    await expect(page.getByRole("textbox", { name: /^Balance/ })).toHaveValue("100.00");
    await page.getByRole("textbox", { name: /^Balance/ }).fill("80.00");
    await page.getByRole("button", { name: "Save changes" }).click();

    await expect(rowWith(page, "Wallet")).toContainText("80.00");
    expect((await api.getBalance(b.uid)).balance).toBe("80.00");
    const adj = await api.listTransactions("?type=balance_adjustment");
    expect(adj.transactions.map((t) => t.amount)).toEqual(["20.00"]);
  });

  test("a balance's page lists its transactions", async ({ page, api }) => {
    const b = await api.createBalance({ name: "Checking", currency: "USD", balance: "500.00" });
    const food = await api.createCategory({ name: "Food" });
    await api.createTransaction({
      type: "expense", balance_uid: b.uid, category_uid: food.uid, amount: "12.50", currency: "USD",
      spent_at: new Date().toISOString(), note: "Sandwich",
    });

    await page.goto("/balances");
    await page.getByRole("link", { name: "Checking" }).click();
    await expect(page).toHaveURL(new RegExp(`/balances/${b.uid}$`));
    await expect(page.getByRole("heading", { name: "Checking" })).toBeVisible();
    await expect(page.locator("#bd-body")).toContainText("Sandwich");
    await expect(page.locator("#bd-body")).toContainText("12.50");
  });

  test("delete a balance together with its transactions", async ({ page, api }) => {
    const b = await api.createBalance({ name: "Old account", currency: "USD", balance: "10.00" });
    const cat = await api.createCategory({});
    await api.createTransaction({
      type: "expense", balance_uid: b.uid, category_uid: cat.uid, amount: "1.00", currency: "USD", spent_at: new Date().toISOString(),
    });

    await page.goto(`/balances/${b.uid}/edit`);
    await page.locator("#b-delete-btn").click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("Old account");
    await dialog.locator("#b-delete-confirm").click();

    await expect(page).toHaveURL(/\/balances$/);
    await expect(page.getByRole("link", { name: "Old account" })).toHaveCount(0);
    expect((await page.request.get(`/api/balances/${b.uid}`)).status()).toBe(404);
    expect((await api.listTransactions(`?balance_uid=${b.uid}`)).count).toBe(0);
  });

  test("hide a balance and show it again", async ({ page, api }) => {
    const b = await api.createBalance({ name: "Rarely used" });

    await page.goto(`/balances/${b.uid}/edit`);
    await page.locator("#b-delete-btn").click();
    await page.getByRole("dialog").locator("#b-delete-hide").click();

    await expect(page).toHaveURL(/\/balances$/);
    await expect(page.getByRole("link", { name: "Rarely used" })).toHaveCount(0);

    await page.getByLabel("Show hidden").check();
    const row = rowWith(page, "Rarely used");
    await expect(row).toContainText("hidden");
    await row.getByRole("button", { name: "Show" }).click();
    await expect(row.locator(".hidden-badge")).toHaveCount(0);

    await page.getByLabel("Show hidden").uncheck();
    await expect(page.getByRole("link", { name: "Rarely used" })).toBeVisible();
  });
});
