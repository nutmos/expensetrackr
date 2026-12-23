import { test, expect, rowWith } from "./fixtures";

test.describe("reports", () => {
  test("income & expenses shows the totals by category", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "100.00" });
    const food = await api.createCategory({ name: "Food", type: "expense" });
    const fun = await api.createCategory({ name: "Fun", type: "expense" });
    const salary = await api.createCategory({ name: "Salary", type: "income" });
    const now = new Date().toISOString();
    for (const [cat, amount] of [[food, "20.00"], [food, "5.00"], [fun, "15.00"]] as const) {
      await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: cat.uid, amount, currency: "USD", spent_at: now });
    }
    await api.createTransaction({ type: "income", balance_uid: wallet.uid, category_uid: salary.uid, amount: "300.00", currency: "USD", spent_at: now });

    await page.goto("/reports");
    await expect(page).toHaveURL(/\/reports\/income-expense/);
    await page.getByRole("button", { name: "This month" }).click();

    const body = page.locator("#report-body");
    await expect(body).toContainText("USD");
    await expect(body).toContainText("Food");
    await expect(body).toContainText("25.00");
    await expect(body).toContainText("Fun");
    await expect(body).toContainText("15.00");
    await expect(body).toContainText("Salary");
    await expect(body).toContainText("300.00");
    // Total expenses 40.00, net 260.00.
    await expect(body).toContainText("40.00");
    await expect(body).toContainText("260.00");
  });

  test("each currency is one line under the combined report (issue #327)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "100.00" });
    const euro = await api.createBalance({ name: "Euro cash", currency: "EUR", balance: "100.00" });
    const food = await api.createCategory({ name: "Food" });
    for (const b of [wallet, euro]) {
      await api.createTransaction({
        type: "expense", balance_uid: b.uid, category_uid: food.uid, amount: "20.00", currency: b.currency, spent_at: new Date().toISOString(),
      });
    }
    const body = page.locator("#report-body");

    // No exchange rate: nothing combined, so every currency is open.
    await page.goto("/reports/income-expense");
    await expect(body.locator(".report-currency")).toHaveCount(3);
    await expect(body.locator("details")).toHaveCount(0);
    await expect(body.getByText("Expenses by category")).toHaveCount(2);
    await expect(body.getByText("Income by category")).toHaveCount(0); // nothing to list

    // With rates (the tests' server has none, so the reply is filled in).
    await page.route("**/api/reports/income-expense?*", async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      json.combined = json.currencies.find((c: { currency: string }) => c.currency === "USD");
      json.conversion.error = null;
      await route.fulfill({ response, json });
    });
    await page.reload();
    const eur = body.locator("details").filter({ hasText: "EUR" });
    await expect(body.locator("details")).toHaveCount(2);
    await expect(eur.locator("summary")).toContainText("Net −20.00");
    await expect(eur.getByText("Expenses by category")).toBeHidden();
    await eur.locator("summary").click();
    await expect(eur.getByText("Expenses by category")).toBeVisible();

    // Assets & liabilities does the same.
    await page.route("**/api/reports/assets-liabilities", async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      json.combined = json.currencies.find((c: { currency: string }) => c.currency === "USD");
      json.conversion.error = null;
      await route.fulfill({ response, json });
    });
    await page.goto("/reports/assets-liabilities");
    await expect(body.locator("details")).toHaveCount(2);
    await expect(eur.locator("summary")).toContainText("Net worth +80.00");
    await expect(eur.getByText("By account")).toBeHidden();
    await eur.locator("summary").click();
    await expect(eur.getByText("By account")).toBeVisible();
  });

  test("report rules sit behind a “What’s counted” disclosure (issue #279)", async ({ page, api }) => {
    void api; // logs the page in
    await page.goto("/reports/income-expense");
    const help = page.locator("#report-income-expense .report-help");
    await expect(help).toContainText("Income and expenses in the chosen dates, by category.");
    await expect(help.getByText(/Transfers, asset purchases/)).toBeHidden();
    await help.getByText("What’s counted").click();
    await expect(help.getByText(/Transfers, asset purchases/)).toBeVisible();
  });

  test("assets & liabilities lists each account", async ({ page, api }) => {
    await api.createBalance({ name: "Checking", currency: "EUR", balance: "1200.00" });
    await api.createBalance({ name: "Car loan", type: "other_liability", currency: "EUR", debt: "700.00" });

    await page.goto("/reports/assets-liabilities");
    const body = page.locator("#report-body");
    await expect(body).toContainText("EUR");
    await expect(body).toContainText("Checking");
    await expect(body).toContainText("1,200.00");
    await expect(body).toContainText("Car loan");
    await expect(body).toContainText("700.00");
    await expect(body).toContainText("500.00"); // net
  });

  test("balance transactions report shows the opening and closing amounts", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const food = await api.createCategory({ name: "Food" });
    await api.createTransaction({
      type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "8.00", currency: "USD",
      spent_at: new Date().toISOString(), note: "Snacks",
    });

    await page.goto(`/reports/balance-transactions?balance=${wallet.uid}`);
    await page.getByRole("button", { name: "All time" }).click();
    const body = page.locator("#report-body");
    await expect(body).toContainText("Snacks");
    await expect(body).toContainText("42.00");
    await expect(page.locator("#rb-export")).toBeEnabled();
  });

  test("balance transactions: several balances, select all, no hidden ones", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const bank = await api.createBalance({ name: "Bank", currency: "USD", balance: "200.00" });
    const old = await api.createBalance({ name: "Old account", currency: "USD", balance: "5.00" });
    expect((await page.request.post(`/api/balances/${old.uid}/hide`)).ok()).toBeTruthy();

    await page.goto(`/reports/balance-transactions?balance=${wallet.uid}`);
    const body = page.locator("#report-body");
    const picker = page.locator("#rb-filter-form .msel");
    await expect(picker.locator(".msel-summary")).toHaveText("Wallet");
    await expect(body.locator(".report-statement")).toHaveCount(1);

    await picker.locator(".msel-button").click();
    // The hidden balance is not offered.
    await expect(picker.locator(".msel-option")).toHaveCount(2);
    await picker.getByRole("searchbox").fill("old");
    await expect(picker.locator(".msel-option")).toHaveCount(0);
    await picker.getByRole("searchbox").fill("");
    await picker.getByRole("button", { name: "Select all" }).click();
    await page.keyboard.press("Escape");
    await expect(picker.locator(".msel-summary")).toHaveText("All balances (2)");
    await expect(body.locator(".report-statement")).toHaveCount(2);
    await expect(rowWith(body, "Bank")).toContainText("200.00");
    await expect(body).not.toContainText("Old account");
    await expect(page).toHaveURL(new RegExp(`balance=[^&]*${bank.uid}`));
    await expect(page.locator("#rb-export")).toBeEnabled();

    // A link naming the hidden balance says it was left out.
    await page.goto(`/reports/balance-transactions?balance=${old.uid},${wallet.uid}`);
    await expect(body.locator(".report-statement")).toHaveCount(1);
    await expect(body).toContainText("A balance in the link is hidden or no longer exists");
  });

  test("balance movement draws a line of the balance over time", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const food = await api.createCategory({ name: "Food" });
    await api.createTransaction({
      type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "8.00", currency: "USD",
      spent_at: new Date().toISOString(),
    });

    await page.goto(`/reports/balance-movement?balance=${wallet.uid}&interval=day`);
    await page.getByRole("button", { name: "This month" }).click();
    const body = page.locator("#report-body");
    await expect(body.locator(".line-chart svg path.lc-line")).toBeVisible();
    await expect(body).toContainText("Closing balance");
    await expect(body).toContainText("42.00");
    await expect(page).toHaveURL(/interval=day/);
    await body.getByText("Show as a table").click();
    await expect(body.locator("table")).toContainText("8.00");
  });

  test("balance movement compares several balances, a chart per currency", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const bank = await api.createBalance({ name: "Bank", currency: "USD", balance: "200.00" });
    const euro = await api.createBalance({ name: "Euro cash", currency: "EUR", balance: "30.00" });

    await page.goto(`/reports/balance-movement?balance=${wallet.uid},${bank.uid},${euro.uid}&interval=day`);
    await page.getByRole("button", { name: "This month" }).click();
    const body = page.locator("#report-body");
    // USD and EUR never share an axis: a section and a chart each.
    await expect(body.locator(".report-currency")).toHaveCount(2);
    await expect(body.locator(".line-chart svg")).toHaveCount(2);
    await expect(body.locator(".line-chart svg path.lc-line")).toHaveCount(3);
    const summary = body.locator("table.movement-summary");
    await expect(summary).toHaveCount(2);
    await expect(rowWith(body, "Bank")).toContainText("200.00");
    await expect(rowWith(body, "Euro cash")).toContainText("30.00");
    await expect(page.locator("#rm-filter-form .msel-summary")).toHaveText("All balances (3)");
  });

  test("balance movement picker: search, select all, clear", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    await api.createBalance({ name: "Bank", currency: "USD", balance: "200.00" });
    await api.createBalance({ name: "Savings", currency: "USD", balance: "900.00" });

    await page.goto(`/reports/balance-movement?balance=${wallet.uid}&interval=day`);
    const body = page.locator("#report-body");
    await expect(body).toContainText("Closing balance");
    const picker = page.locator("#rm-filter-form .msel");
    await expect(picker.locator(".msel-summary")).toHaveText("Wallet");

    // Search narrows the list; ticking a match adds it when the panel closes.
    await picker.locator(".msel-button").click();
    await picker.getByRole("searchbox").fill("sav");
    await expect(picker.locator(".msel-option")).toHaveCount(1);
    await picker.getByRole("checkbox", { name: /Savings/ }).check();
    await page.keyboard.press("Escape");
    await expect(picker.locator(".msel-summary")).toHaveText(/^(Wallet, Savings|Savings, Wallet)$/);
    await expect(body.locator(".line-chart svg path.lc-line")).toHaveCount(2);
    await expect(page).toHaveURL(/balance=[^&]*%2C/);

    // Select all, then Clear.
    await picker.locator(".msel-button").click();
    await picker.getByRole("button", { name: "Select all" }).click();
    await expect(picker.locator(".msel-summary")).toHaveText("All balances (3)");
    await page.keyboard.press("Escape");
    await expect(body.locator(".line-chart svg path.lc-line")).toHaveCount(3);
    await picker.locator(".msel-button").click();
    await picker.getByRole("button", { name: "Clear" }).click();
    await page.keyboard.press("Escape");
    await expect(page.locator("#report-status")).toHaveText("Choose at least one balance.");
  });
});
