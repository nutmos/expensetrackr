import { inflateSync } from "node:zlib";
import { test, expect, rowWith, type Api } from "./fixtures";

// The drawing commands of a PDF made by the browser, as text.
function pdfContent(pdf: Buffer): string {
  let out = "";
  for (let at = 0; (at = pdf.indexOf("stream\n", at)) >= 0;) {
    const start = at + "stream\n".length, end = pdf.indexOf("endstream", start);
    if (end < 0) break;
    try { out += inflateSync(pdf.subarray(start, end)).toString("latin1"); } catch { /* not a compressed stream */ }
    at = end + "endstream".length;
  }
  return out;
}

// Plans a transaction that waits to be confirmed, so the server's own job
// never posts it during a test.
async function planTransaction(api: Api, input: Record<string, unknown>): Promise<void> {
  await api.createTransaction({ ...input, status: "planned", auto_post: false });
}

test.describe("reports", () => {
  test("an overdrawn account is not drawn like money you own (issue #333)", async ({ page, api }) => {
    await api.createBalance({ name: "Checking", currency: "USD", balance: "100.00" });
    const bills = await api.createBalance({ name: "Bills", currency: "USD", balance: "0.00" });
    const fees = await api.createCategory({ name: "Fees" });
    await api.createTransaction({
      type: "expense", balance_uid: bills.uid, category_uid: fees.uid, amount: "8.00", currency: "USD", spent_at: new Date().toISOString(),
    });
    await page.goto("/reports/assets-liabilities");
    const fill = (name: string) => page.locator("#report-body").getByRole("listitem").filter({ hasText: name }).locator(".bar-fill");
    await expect(fill("Bills")).toHaveCSS("background-color", "rgb(220, 38, 38)");
    await expect(fill("Checking")).toHaveCSS("background-color", "rgb(22, 163, 74)");

    // A statement's Total row is as large as the rows it adds up.
    await page.goto(`/reports/balance-transactions?balance=${bills.uid}`);
    const size = (cell: string) => page.locator(`table.statement ${cell}`).first().evaluate((e) => getComputedStyle(e).fontSize);
    await page.getByText("Show transactions", { exact: true }).click();
    await expect(page.locator("table.statement tfoot")).toBeVisible();
    expect(await size("tfoot th.num")).toBe(await size("tbody td.num"));
  });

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
    // Ordinary spending is grey, not a warning (issue #329).
    await expect(body.locator(".bar-fill.bar-expense").first()).toHaveCSS("background-color", "rgb(100, 116, 139)");
    await expect(body).toContainText("25.00");
    await expect(body).toContainText("Fun");
    await expect(body).toContainText("15.00");
    await expect(body).toContainText("Salary");
    await expect(body).toContainText("300.00");
    // Total expenses 40.00, net 260.00.
    await expect(body).toContainText("40.00");
    await expect(body).toContainText("260.00");
    // The net comes first, with its currency (issue #326).
    await expect(body.locator(".report-currency > :nth-child(2)")).toHaveText("Net (income − expenses) +260.00 USD");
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

  test("an invalid range is marked and drops the old report (issue #324)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    await api.createBalance({ name: "Savings", currency: "USD", balance: "70.00" });
    const body = page.locator("#report-body");
    for (const [path, id] of [["income-expense", "r"], ["balance-transactions", "rb"], ["balance-movement", "rm"]]) {
      const now = new Date().toISOString();
      const food = await api.createCategory({ name: `Food ${id}` });
      await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "1.00", currency: "USD", spent_at: now });
      await page.goto(`/reports/${path}`);
      await expect(body).not.toBeEmpty();
      const form = page.locator(`#${id}-filter-form`);
      const to = page.locator(`#${id}-to`);
      await page.locator(`#${id}-from`).fill("2026-03-02");
      await to.fill("2026-03-01");
      await form.evaluate((f: HTMLFormElement) => f.requestSubmit());
      await expect(form.getByRole("alert")).toHaveText("“To” must not be earlier than “From”.");
      await expect(to).toHaveAttribute("aria-invalid", "true");
      await expect(body).toBeEmpty();

      await form.getByRole("button", { name: "This month" }).click();
      await expect(form.getByRole("alert")).toHaveCount(0);
      await expect(to).not.toHaveAttribute("aria-invalid", "true");
      await expect(body).not.toBeEmpty();

      // The same for a range in the URL.
      await page.goto(`/reports/${path}?from=2026-03-02&to=2026-03-01`);
      await expect(form.getByRole("alert")).toHaveText("“To” must not be earlier than “From”.");
      await expect(to).toHaveAttribute("aria-invalid", "true");
      await expect(body).toBeEmpty();

      // Another balance or interval does not ask for the invalid range.
      if (id === "r") continue;
      const asked: string[] = [];
      page.on("request", (r) => { if (r.url().includes(`/api/reports/${path}`)) asked.push(r.url()); });
      await form.locator(".msel-button").click();
      await form.locator(".msel-option", { hasText: "Savings" }).getByRole("checkbox").check();
      await page.keyboard.press("Escape");
      if (id === "rm") await page.locator("#rm-interval").selectOption("week");
      await expect(form.getByRole("alert")).toBeVisible();
      await expect(to).toHaveAttribute("aria-invalid", "true");
      await expect(body).toBeEmpty();
      expect(asked).toEqual([]);

      // With the range corrected, the new choice applies.
      await form.getByRole("button", { name: "This month" }).click();
      await expect(form.getByRole("alert")).toHaveCount(0);
      await expect(body).toContainText("Savings");
    }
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

    // The bars are printed too (issue #325).
    await page.emulateMedia({ media: "print" });
    await expect(body.locator(".bar-fill").first()).toHaveCSS("print-color-adjust", "exact");
    // The PDF fills a shape with the bars' green, rgb(22, 163, 74).
    expect(pdfContent(await page.pdf())).toMatch(/\.086\d* \.639\d* \.29\d* rg/);
  });

  test("a missing exchange rate points to the currencies below (issue #322)", async ({ page, api }) => {
    // No exchange rates in these tests, so two currencies can't be combined.
    await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    await api.createBalance({ name: "Euro cash", currency: "EUR", balance: "30.00" });
    await page.goto("/reports/assets-liabilities");
    const sections = page.locator("#report-body .report-currency");
    await expect(sections).toHaveCount(3);
    await expect(sections.first()).toContainText("Each currency is shown on its own below");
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

    // One date format on the whole page (issue #331).
    await page.goto(`/reports/balance-transactions?balance=${wallet.uid}&from=2026-02-01&to=2026-02-28`);
    const label = (id: string) => page.locator(".picker-field").filter({ has: page.locator(id) }).locator(".picker-text");
    await expect(label("#rb-from")).toHaveText("01 Feb 2026");
    await expect(body).toContainText("01 Feb 2026 to 28 Feb 2026");
    await page.locator("#rb-to").fill("2026-03-05");
    await expect(label("#rb-to")).toHaveText("05 Mar 2026");
    await page.getByRole("button", { name: "All time" }).click();
    await expect(label("#rb-from")).toHaveText("");
    await page.goto("/transactions?from=2026-02-01&to=2026-02-28");
    await expect(label("#filter-from")).toHaveText("01 Feb 2026");
    await page.goto(`/balances/${wallet.uid}?from=2026-02-01&to=2026-02-28`);
    await expect(label("#bd-from")).toHaveText("01 Feb 2026");
    await expect(label("#bd-to")).toHaveText("28 Feb 2026");
  });

  test("balance transactions: the table is closed until opened, and always printed (issue #508)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const bank = await api.createBalance({ name: "Bank", currency: "USD", balance: "200.00" });
    await page.goto(`/reports/balance-transactions?balance=${wallet.uid},${bank.uid}`);
    const tables = page.locator("#report-body .report-statement table.statement");
    const toggles = page.getByText("Show transactions", { exact: true });
    await expect(tables).toHaveCount(2);
    await expect(tables.nth(0)).toBeHidden();
    await expect(tables.nth(1)).toBeHidden();
    await expect(page.locator("#report-body .report-summary").first()).toBeVisible();

    await toggles.first().click();
    await expect(tables.nth(0)).toBeVisible();
    await expect(tables.nth(1)).toBeHidden();

    // Printing opens the others, then closes them again.
    await page.emulateMedia({ media: "print" });
    await page.evaluate(() => window.dispatchEvent(new Event("beforeprint")));
    await expect(tables.nth(0)).toBeVisible();
    await expect(tables.nth(1)).toBeVisible();
    await expect(toggles.first()).toBeHidden();
    await page.evaluate(() => window.dispatchEvent(new Event("afterprint")));
    await page.emulateMedia({ media: "screen" });
    await expect(tables.nth(0)).toBeVisible();
    await expect(tables.nth(1)).toBeHidden();

    // An opened table stays open when the range changes.
    await page.locator("#rb-filter-form").getByRole("button", { name: "All time" }).click();
    await expect(page).toHaveURL(/all=1/);
    await expect(tables).toHaveCount(2);
    await expect(tables.nth(0)).toBeVisible();
    await expect(tables.nth(1)).toBeHidden();
  });

  test("balance transactions names asset sales (issue #321)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const gold = await api.createBalance({ name: "Gold", type: "other_asset", currency: "USD", balance: "500.00" });
    await api.createTransaction({
      type: "asset_sale", balance_uid: wallet.uid, to_balance_uid: gold.uid, amount: "200.00", currency: "USD",
      spent_at: new Date().toISOString(),
    });

    await page.goto(`/reports/balance-transactions?balance=${wallet.uid}`);
    await expect(rowWith(page.locator("#report-body"), "Gold").locator("td.type")).toHaveText("Asset sale");
  });

  for (const [report, prefix, result] of [
    ["balance-transactions", "rb", ".report-statement"],
    ["balance-movement", "rm", ".line-chart svg path.lc-line"],
  ]) {
    test(`${report}: default, select all and saved links omit hidden balances (issue #478)`, async ({ page, api }) => {
      // The hidden account would sort first if it were offered.
      const old = await api.createBalance({ name: "Archived", balance: "5.00" });
      const wallet = await api.createBalance({ name: "Wallet", balance: "50.00" });
      const bank = await api.createBalance({ name: "Bank", balance: "200.00" });
      expect((await page.request.post(`/api/balances/${old.uid}/hide`)).ok()).toBeTruthy();

      const body = page.locator("#report-body");
      const picker = page.locator(`#${prefix}-filter-form .msel`);
      const selection = () => new URL(page.url()).searchParams.get("balance");
      const requested: string[] = [];
      page.on("request", (req) => {
        const url = new URL(req.url());
        if (url.pathname === `/api/reports/${report}`) requested.push(url.searchParams.get("balance_uid")!);
      });
      await page.goto(`/reports/${report}`);
      await expect(body.locator(result)).toHaveCount(1);
      await expect(picker.locator(".msel-summary")).toHaveText("Bank");
      expect(selection()).toBe(bank.uid);

      await picker.locator(".msel-button").click();
      await expect(picker.locator(".msel-option")).toHaveCount(2);
      await picker.getByRole("searchbox").fill("archived");
      await expect(picker.locator(".msel-option")).toHaveCount(0);
      await picker.getByRole("searchbox").fill("");
      await picker.getByRole("button", { name: "Select all" }).click();
      await page.keyboard.press("Escape");
      await expect(picker.locator(".msel-summary")).toHaveText("All balances (2)");
      await expect(body.locator(result)).toHaveCount(2);
      await expect(rowWith(body, "Bank")).toContainText("200.00");
      await expect(body).not.toContainText("Archived");
      expect(selection()).toBe(`${bank.uid},${wallet.uid}`);
      if (prefix === "rb") await expect(page.locator("#rb-export")).toBeEnabled();

      await page.goto(`/reports/${report}?balance=${old.uid},${wallet.uid}`);
      await expect(body.locator(result)).toHaveCount(1);
      await expect(body).toContainText("A balance in the link is hidden or no longer exists");
      await expect(picker.locator(".msel-summary")).toHaveText("Wallet");
      expect(selection()).toBe(wallet.uid);
      expect(new Set(requested)).toEqual(new Set([bank.uid, wallet.uid]));
    });

    test(`${report}: refreshing never reuses a hidden or stale balance (issue #478)`, async ({ page, api }) => {
      const wallet = await api.createBalance({ name: "Wallet", balance: "50.00" });
      const body = page.locator("#report-body");
      const status = page.locator("#report-status");
      const picker = page.locator(`#${prefix}-filter-form .msel-button`);
      const tab = page.locator(`#report-tabs a[href="/reports/${report}"]`);
      await page.goto(`/reports/${report}?balance=${wallet.uid}`);
      await expect(body.locator(result)).toHaveCount(1);
      await page.locator('#report-tabs a[href="/reports/income-expense"]').click();
      expect((await page.request.post(`/api/balances/${wallet.uid}/hide`)).ok()).toBeTruthy();

      // Back keeps the old picker in the DOM and restores the now-hidden UID.
      const requests: string[] = [];
      page.on("request", (req) => {
        if (new URL(req.url()).pathname === `/api/reports/${report}`) requests.push(req.url());
      });
      let release!: () => void;
      const pending = new Promise<void>((resolve) => { release = resolve; });
      await page.route("**/api/balances", async (route) => {
        await pending;
        await route.continue();
      }, { times: 1 });
      await page.goBack();
      try {
        await expect(status).toContainText("Loading balances");
        await expect(picker).toBeDisabled();
        await expect(picker).not.toContainText("Wallet");
        if (prefix === "rb") await expect(page.locator("#rb-export")).toBeDisabled();
      } finally {
        release();
      }
      await expect(status).toContainText(/add a balance or unhide/i);
      await expect(body).toContainText("A balance in the link is hidden or no longer exists");
      await expect(body.locator(result)).toHaveCount(0);
      await expect(picker).toBeDisabled();
      expect(new URL(page.url()).searchParams.has("balance")).toBe(false);
      expect(requests).toEqual([]);

      expect((await page.request.post(`/api/balances/${wallet.uid}/unhide`)).ok()).toBeTruthy();
      await tab.click();
      await expect(picker).toBeEnabled();
      await expect(picker).toContainText("Wallet");
      await expect(body.locator(result)).toHaveCount(1);

      requests.length = 0;
      await page.route("**/api/balances", (route) => route.fulfill({ status: 500, json: {} }), { times: 1 });
      await tab.click();
      await expect(status).toContainText(/could not load balances/i);
      await expect(picker).toBeDisabled();
      await expect(picker).not.toContainText("Wallet");
      await expect(body.locator(result)).toHaveCount(0);
      expect(requests).toEqual([]);
    });

    test(`${report}: failed requests keep the link or explain what was left out (issue #478)`, async ({ page, api }) => {
      const old = await api.createBalance({ name: "Archived", balance: "5.00" });
      const wallet = await api.createBalance({ name: "Wallet", balance: "50.00" });
      expect((await page.request.post(`/api/balances/${old.uid}/hide`)).ok()).toBeTruthy();
      const body = page.locator("#report-body");
      const status = page.locator("#report-status");
      const selection = () => new URL(page.url()).searchParams.get("balance");
      const omitted = "A balance in the link is hidden or no longer exists";

      // The list fails: the link is untouched, so a reload retries it.
      await page.route("**/api/balances", (route) => route.fulfill({ status: 500, json: {} }), { times: 1 });
      await page.goto(`/reports/${report}?balance=${old.uid},${wallet.uid}`);
      await expect(status).toContainText(/could not load balances/i);
      expect(selection()).toBe(`${old.uid},${wallet.uid}`);
      await page.reload();
      await expect(body.locator(result)).toHaveCount(1);
      await expect(body).toContainText(omitted);
      expect(selection()).toBe(wallet.uid);

      // The report fails: the hidden balance has left the URL, so say so.
      await page.route(`**/api/reports/${report}?*`, (route) => route.fulfill({ status: 500, json: { error: "Report failed" } }), { times: 1 });
      await page.goto(`/reports/${report}?balance=${old.uid},${wallet.uid}`);
      await expect(status).toContainText("Report failed");
      await expect(body).toContainText(omitted);
      await expect(body.locator(result)).toHaveCount(0);
      expect(selection()).toBe(wallet.uid);

      // So does a range the page refuses to load.
      await page.goto(`/reports/${report}?balance=${old.uid},${wallet.uid}&from=2026-02-01&to=2026-01-01`);
      await expect(page.locator(`#${prefix}-to`)).toHaveAttribute("aria-invalid", "true");
      await expect(body).toContainText(omitted);
    });
  }

  test("report filters apply at once and mark the preset in use (issue #328)", async ({ page, api }) => {
    await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const exportPDF = page.getByRole("button", { name: "Export PDF" });
    await page.goto("/reports/income-expense");
    const form = page.locator("#r-filter-form");
    const thisMonth = form.getByRole("button", { name: "This month" });
    await expect(thisMonth).toHaveAttribute("aria-pressed", "true");
    await expect(exportPDF).toBeHidden();

    await page.locator("#r-from").fill("2020-01-15");
    await expect(page).toHaveURL(/from=2020-01-15/);
    await expect(thisMonth).toHaveAttribute("aria-pressed", "false");
    // Enter applies the date even when the browser has not reported a change yet.
    await page.locator("#r-from").evaluate((i: HTMLInputElement) => { i.value = "2020-01-16"; });
    await page.locator("#r-from").press("Enter");
    await expect(page).toHaveURL(/from=2020-01-16/);
    await form.getByRole("button", { name: "All time" }).click();
    await expect(form.getByRole("button", { name: "All time" })).toHaveAttribute("aria-pressed", "true");

    await page.goto("/reports/balance-transactions");
    await expect(exportPDF).toBeEnabled();
    // The filter shows the period; the statement repeats it only in print.
    const period = page.locator("#report-body").getByText(/Period:/).last();
    await expect(period).toBeHidden();
    await page.emulateMedia({ media: "print" });
    await expect(period).toBeVisible();
    await page.emulateMedia({ media: "screen" });

    // The height shared by the filter controls stays out of the open dropdown.
    const height = (el: string) => page.locator(`#rb-filter-form ${el}`).first().evaluate((e) => e.getBoundingClientRect().height);
    await page.locator("#rb-filter-form .msel-button").click();
    await expect(page.locator("#rb-filter-form .msel-panel")).toBeVisible();
    expect(await height(".msel-button")).toBe(await height("[data-preset]"));
    expect(await height(".msel-option input")).toBeLessThan(20);
    expect(await height(".msel-tools button")).toBeLessThan(32);

    await page.goto("/reports/budgets");
    const currentMonth = page.locator("#rbu-filter-form").getByRole("button", { name: "This month" });
    await expect(currentMonth).toHaveAttribute("aria-pressed", "true");
    await page.locator("#rbu-month").fill("2020-02");
    await expect(page).toHaveURL(/month=2020-02/);
    await expect(currentMonth).toHaveAttribute("aria-pressed", "false");
  });

  test("balance movement draws a line of the balance over time", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const food = await api.createCategory({ name: "Food" });
    await api.createTransaction({
      type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "8.00", currency: "USD",
      spent_at: new Date().toISOString(),
    });

    // Several days: on the 1st, "This month" is one day, a dot without a line.
    const day = (ago: number) => new Date(Date.now() - ago * 24 * 60 * 60 * 1000).toISOString().slice(0, 10);
    await page.goto(`/reports/balance-movement?balance=${wallet.uid}&interval=day&from=${day(5)}&to=${day(0)}`);
    const body = page.locator("#report-body");
    await expect(body.locator(".line-chart svg path.lc-line")).toBeVisible();
    const thisMonth = page.locator("#rm-filter-form").getByRole("button", { name: "This month" });
    await thisMonth.click();
    await expect(thisMonth).toHaveAttribute("aria-pressed", "true");
    await expect(body.locator(".line-chart svg path.lc-line")).toHaveCount(1);
    await expect(body).toContainText("Closing balance");
    await expect(body).toContainText("42.00");
    await expect(page).toHaveURL(/interval=day/);
    await body.getByText("Show as a table").click();
    await expect(body.locator("table")).toContainText("8.00");
  });

  test("balance movement fills the area only when the axis includes zero (issue #320)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "1000.00" });
    const food = await api.createCategory({ name: "Food" });
    const daysAgo = (n: number) => new Date(Date.now() - n * 24 * 60 * 60 * 1000).toISOString();
    for (const n of [1, 0]) {
      await api.createTransaction({
        type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "10.00", currency: "USD", spent_at: daysAgo(n),
      });
    }
    const url = (from: number) =>
      `/reports/balance-movement?balance=${wallet.uid}&interval=day&from=${daysAgo(from).slice(0, 10)}&to=${daysAgo(0).slice(0, 10)}`;
    const chart = page.locator("#report-body .line-chart svg");
    const zero = chart.locator("line.lc-zero");

    // 990 to 980: the axis starts near 980, so a fill would exaggerate the drop.
    await page.goto(url(1));
    await expect(chart.locator("path.lc-line")).toBeVisible();
    await expect(zero).toHaveCount(0);
    await expect(chart.locator("path.lc-area")).toHaveCount(0);

    // From before the balance existed: the axis starts at zero.
    await page.goto(url(3));
    await expect(chart.locator("path.lc-line")).toBeVisible();
    await expect(zero).toHaveCount(1);
    await expect(chart.locator("path.lc-area")).toHaveCount(1);
  });

  test("balance movement compares balances of every currency in one chart (issue #381)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const bank = await api.createBalance({ name: "Bank", currency: "USD", balance: "200.00" });
    const euro = await api.createBalance({ name: "Euro cash", currency: "EUR", balance: "30.00" });

    await page.goto(`/reports/balance-movement?balance=${wallet.uid},${bank.uid},${euro.uid}&interval=day`);
    await page.getByRole("button", { name: "This month" }).click();
    const body = page.locator("#report-body");
    // No exchange rate: USD and EUR can't share an axis, so a section and a chart each.
    await expect(body).toContainText("Can't show amounts in USD: no exchange rate for EUR.");
    await expect(body.locator(".report-currency")).toHaveCount(2);
    await expect(body.locator(".line-chart svg")).toHaveCount(2);
    await expect(body.locator(".line-chart svg path.lc-line")).toHaveCount(3);
    const summary = body.locator("table.movement-summary");
    await expect(summary).toHaveCount(2);
    // The colour key is beside the name, not above it (issue #323).
    const key = summary.locator(".lc-name").first();
    await expect(key).toHaveCSS("display", "inline-flex");
    const [line, name] = [await key.locator(".lc-swatch").boundingBox(), await key.locator("span").last().boundingBox()];
    expect(line!.x + line!.width).toBeLessThanOrEqual(name!.x);
    await expect(rowWith(body, "Bank")).toContainText("200.00");
    await expect(rowWith(body, "Euro cash")).toContainText("30.00");
    await expect(page.locator("#rm-filter-form .msel-summary")).toHaveText("All balances (3)");

    // With rates (the tests' server has none, so the reply is filled in): one
    // section in the base currency.
    await page.route("**/api/reports/balance-movement?*", async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      if (json.balance.currency === "EUR") {
        const conv = (v: string) => (Number(v) * 1.2).toFixed(2);
        const { opening_amount, closing_amount, money_in, money_out, net, low, high, points } = json;
        json.converted = {
          currency: "USD", opening_amount: conv(opening_amount), closing_amount: conv(closing_amount),
          money_in: conv(money_in), money_out: conv(money_out), net: conv(net),
          low: { ...low, amount: conv(low.amount) }, high: { ...high, amount: conv(high.amount) },
          points: points.map((p: { amount: string; money_in: string; money_out: string }) =>
            ({ ...p, amount: conv(p.amount), money_in: conv(p.money_in), money_out: conv(p.money_out) })),
        };
        json.conversion.error = null;
        json.conversion.rates = [{ from: "EUR", to: "USD", rate: "1.2", date: "2026-10-06", source: "frankfurter" }];
      }
      await route.fulfill({ response, json });
    });
    await page.reload();
    await expect(body.locator(".report-currency")).toHaveCount(1);
    await expect(body.locator(".line-chart svg")).toHaveCount(1);
    await expect(body.locator(".line-chart svg path.lc-line")).toHaveCount(3);
    await expect(summary).toHaveCount(1);
    await expect(rowWith(summary, "Euro cash")).toContainText("36.00");
    await expect(rowWith(summary, "Euro cash")).toContainText("30.00 EUR");
    await expect(summary.locator(".own-amount")).toHaveCount(2); // opening and closing of Euro cash only
    await expect(body).toContainText("1 EUR = 1.2 USD");
    // Every balance has its own colour, also across currencies.
    const colours = await body.locator(".lc-line").evaluateAll((l) => l.map((e) => getComputedStyle(e).stroke));
    expect(new Set(colours).size).toBe(3);

    // One balance on its own is in the base currency too.
    await page.goto(`/reports/balance-movement?balance=${euro.uid}&interval=day`);
    await expect(body.locator(".report-summary")).toContainText("36.00");
    await expect(body.locator(".report-summary")).toContainText("30.00 EUR");
    await expect(body.locator(".report-currency")).toHaveCount(0);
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

  test("budgets show planned spending apart from spent (issue #407) @mobile", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "1000.00" });
    const travel = { balance_uid: wallet.uid, currency: "USD", spent_at: "2026-03-10T12:00:00Z" };
    const budget = async (name: string, spent: string, planned?: string) => {
      const cat = await api.createCategory({ name, budget: "100", budget_currency: "USD" });
      await api.createTransaction({ ...travel, type: "expense", category_uid: cat.uid, amount: spent });
      if (planned) await planTransaction(api, { ...travel, type: "expense", category_uid: cat.uid, amount: planned });
    };
    await budget("Coffee", "25.00");
    await budget("Food", "40.00", "20.00");
    const body = page.locator("#report-body");
    const row = (name: string) => body.getByRole("listitem").filter({ hasText: name });
    const width = async (name: string, part: string) => (await row(name).locator(part).boundingBox())!.width;

    await page.goto("/reports/budgets?month=2026-03");
    // Nothing planned: the row is as it always was.
    await expect(row("Coffee").locator(".bar-value span")).toHaveText(["25.00 · 25%", "75.00 left"]);
    await expect(row("Coffee").locator(".bar-planned")).toHaveCount(0);
    // Planned: said in text, and drawn after spent, half as wide.
    await expect(row("Food").locator(".bar-value span")).toHaveText(["40.00 · 40%", "60.00 left", "+ 20.00 planned"]);
    expect(await width("Food", ".bar-planned") / await width("Food", ".bar-fill:not(.bar-planned)")).toBeCloseTo(0.5, 1);
    await expect(body).not.toContainText("over");

    // Together over budget: the bars make room, and it is said for the month too.
    await budget("Travel", "70.00", "45.50");
    await page.reload();
    await expect(row("Travel").locator(".bar-value span")).toHaveText(
      ["70.00 · 70%", "30.00 left", "+ 45.50 planned", "15.50 over with planned"]);
    await expect(body).toContainText("1 category goes over budget with planned spending.");
    await expect(body.locator(".bar-limit")).toHaveCount(3);
    const track = (await row("Travel").locator(".bar-track").boundingBox())!;
    const planned = (await row("Travel").locator(".bar-planned").boundingBox())!;
    expect(planned.x + planned.width).toBeCloseTo(track.x + track.width, 0);

    // Overspent already: planned adds to it, without a second warning.
    await budget("Gifts", "120.00", "5.00");
    await page.reload();
    await expect(row("Gifts").locator(".bar-value span")).toHaveText(["120.00 · 120%", "20.00 over", "+ 5.00 planned"]);
    await expect(body).toContainText("1 category is over budget.");
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });

  test("balance movement projects planned transactions as a dashed line (issue #409)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "50.00" });
    const card = await api.createBalance({ name: "Card", type: "credit_card", currency: "USD", debt: "10.00", limit: "500.00" });
    const bank = await api.createBalance({ name: "Bank", currency: "USD", balance: "80.00" });
    const food = await api.createCategory({ name: "Food" });
    const pay = await api.createCategory({ name: "Pay", type: "income" });
    const inDays = (n: number) => new Date(Date.now() + n * 24 * 60 * 60 * 1000).toISOString();
    const shown = (n: number) =>
      new Date(inDays(n)).toLocaleDateString("en-GB", { day: "2-digit", month: "short", year: "numeric", timeZone: "UTC" }).replace("Sept", "Sep");
    const url = (uids: string[], from: number, to: number) =>
      `/reports/balance-movement?balance=${uids.join(",")}&interval=day&from=${inDays(from).slice(0, 10)}&to=${inDays(to).slice(0, 10)}`;
    const body = page.locator("#report-body");
    const recorded = body.locator(".lc-dot:not(.lc-projected)"), projected = body.locator(".lc-dot.lc-projected");
    const rows = body.locator(".movement-table tbody tr");
    const noOverflow = async () =>
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);

    const plan = { currency: "USD", balance_uid: wallet.uid };
    await planTransaction(api, { ...plan, type: "expense", category_uid: food.uid, amount: "20.00", spent_at: inDays(-1) }); // its date has passed
    await planTransaction(api, { ...plan, type: "transfer", to_balance_uid: card.uid, amount: "40.00", spent_at: inDays(2) });
    await planTransaction(api, { ...plan, type: "income", category_uid: pay.uid, amount: "100.00", spent_at: inDays(4) });
    await planTransaction(api, { ...plan, balance_uid: card.uid, type: "expense", category_uid: food.uid, amount: "75.00", spent_at: inDays(3) });

    await page.goto(url([wallet.uid], -1, 5));
    // The recorded line still stops at today (issue #319).
    await expect(recorded).toHaveCount(2);
    await expect(projected).toHaveCount(6);
    await expect(body.locator(".lc-line.lc-projected")).toHaveCSS("stroke-dasharray", "5px, 5px");
    await expect(body.locator(".report-projection")).toHaveText(
      `Wallet: with 3 planned transactions, the lowest projected balance is −10.00 USD on ${shown(2)}, below zero.`);
    await expect(body.locator(".lc-legend")).toHaveText("RecordedProjected");
    await expect(body.locator(".report-summary")).toContainText("50.00");
    await expect(body.getByRole("img", { name: `projected to be 90.00 USD on ${shown(5)}` })).toBeVisible();
    await body.getByText("Show as a table").click();
    await expect(rows).toHaveCount(7);
    await expect(rows.nth(1).locator("td").last()).toHaveText("30.00"); // today: 50.00 recorded
    await expect(rows.nth(3).locator("td").last()).toHaveText("−10.00");
    await expect(rows.nth(3).locator("td").nth(4)).toHaveText(""); // nothing recorded yet
    const box = (await body.locator(".lc-hit").boundingBox())!;
    await body.locator(".lc-hit").hover({ position: { x: box.width - 3, y: 20 } });
    await expect(body.locator(".lc-tip")).toContainText("Projected balance 90.00 USD");

    // Compared: only the balances with something planned have a dashed line.
    await page.goto(url([wallet.uid, card.uid, bank.uid], -1, 5));
    await expect(body.locator(".lc-line:not(.lc-projected)")).toHaveCount(3);
    await expect(body.locator(".lc-line.lc-projected")).toHaveCount(2);
    await expect(body.locator(".report-projection").last()).toHaveText(
      `Card: with 2 planned transactions, the highest projected debt is 45.00 USD on ${shown(3)}.`);
    await body.getByText("Show as a table").click();
    await expect(body.locator(".movement-table thead th")).toHaveText(["Day", "Bank", "Wallet", "Wallet (projected)", "Card", "Card (projected)"]);
    await expect(rows).toHaveCount(7);
    await body.locator(".lc-hit").hover({ position: { x: 150, y: 20 } });
    await page.setViewportSize({ width: 390, height: 844 });
    await noOverflow();
    await page.goto(url([wallet.uid], -1, 5));
    await expect(projected).toHaveCount(6);
    await noOverflow();

    // After today there is a projection to draw, but only with something planned.
    await page.goto(url([wallet.uid], 2, 5));
    await expect(recorded).toHaveCount(0);
    await expect(projected).toHaveCount(4);
    await page.goto(url([bank.uid], 2, 5));
    await expect(body).toContainText("This range is after today");
    await page.goto(url([bank.uid], -1, 5));
    await expect(recorded).toHaveCount(2);
    await expect(body.locator(".lc-projected, .report-projection, .lc-legend")).toHaveCount(0);
  });
});
