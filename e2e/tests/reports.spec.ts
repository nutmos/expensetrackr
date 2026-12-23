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

  test("balance movement stops at today, or at the last future transaction (issue #319)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const food = await api.createCategory({ name: "Food" });
    const inDays = (n: number) => new Date(Date.now() + n * 24 * 60 * 60 * 1000).toISOString();
    const url = (from: number, to: number) =>
      `/reports/balance-movement?balance=${wallet.uid}&interval=day&from=${inDays(from).slice(0, 10)}&to=${inDays(to).slice(0, 10)}`;
    const body = page.locator("#report-body");
    const dots = body.locator(".lc-dot");

    await page.goto(url(-1, 5));
    await expect(dots).toHaveCount(2);
    await body.getByText("Show as a table").click();
    await expect(body.locator(".movement-table tbody tr")).toHaveCount(2);

    await page.goto(url(2, 5));
    await expect(body).toContainText("This range is after today");
    await expect(dots).toHaveCount(0);

    await api.createTransaction({
      type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "8.00", currency: "USD", spent_at: inDays(3),
    });
    await page.goto(url(-1, 5));
    await expect(dots).toHaveCount(5);
    // Past the end of the line, the tooltip stays on its last point.
    const day = (n: number) => String(Number(inDays(n).slice(8, 10)));
    const hoverEnd = async () => {
      const box = (await body.locator(".lc-hit").boundingBox())!;
      await body.locator(".lc-hit").hover({ position: { x: box.width - 3, y: 20 } });
    };
    await hoverEnd();
    await expect(body.locator(".lc-tip-when")).toHaveText(new RegExp(`^0?${day(3)} `));
    await expect(body.locator(".lc-tip")).toContainText("42.00");

    // By week: the week of today is the last one drawn.
    const bank = await api.createBalance({ name: "Bank", currency: "USD", balance: "200.00" });
    await page.goto(url(-7, 28).replace(wallet.uid, bank.uid).replace("interval=day", "interval=week"));
    await expect(dots).toHaveCount(2);

    // Compared: each line stops at its own end, with its name beside it.
    await page.goto(url(-1, 5).replace(wallet.uid, `${wallet.uid},${bank.uid}`));
    await expect(body.locator(".lc-line")).toHaveCount(2);
    await expect(dots).toHaveCount(5 + 2);
    const nameX = async (name: string) => (await body.locator(".lc-end", { hasText: name }).boundingBox())!.x;
    expect(await nameX("Bank")).toBeLessThan((await nameX("Wallet")) - 50);
    await body.getByText("Show as a table").click();
    await expect(body.locator(".movement-table tbody tr")).toHaveCount(5);
    await hoverEnd();
    await expect(body.locator(".lc-tip-row")).toHaveCount(1); // only Wallet is known that day
  });
});
