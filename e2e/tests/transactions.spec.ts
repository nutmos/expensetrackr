import { test, expect, choose, rowWith, type Api, type Transaction } from "./fixtures";
import type { Page } from "@playwright/test";

async function setup(api: Api) {
  const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "100.00" });
  const savings = await api.createBalance({ name: "Savings", currency: "USD", balance: "0.00" });
  const food = await api.createCategory({ name: "Food", type: "expense" });
  const salary = await api.createCategory({ name: "Salary", type: "income" });
  return { wallet, savings, food, salary };
}

const form = (page: Page) => page.locator("#transaction-form");
const combo = (page: Page, id: string) => page.locator(`#cb-${id}-input`);

// Opens a list row's actions menu and picks an item (issue #276).
async function rowActions(page: Page, rowText: string, item: string) {
  await rowWith(page.locator("#transaction-table"), rowText).getByRole("button", { name: /^Actions for/ }).click();
  await page.getByRole("menu").getByRole("menuitem", { name: item }).click();
}

test.describe("transactions", () => {
  test("add an expense through the form; the balance goes down", async ({ page, api }) => {
    const { wallet } = await setup(api);

    await page.goto("/transactions");
    await page.getByRole("link", { name: "+ Add transaction" }).click();
    await expect(page.getByRole("heading", { name: "What kind of transaction?" })).toBeVisible();
    await page.getByRole("link", { name: /^Expense/ }).click();
    await expect(page).toHaveURL(/\/transactions\/new\?type=expense$/);

    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    // Choosing the account sets the currency to its currency.
    await expect(page.locator("#currency")).toHaveValue("USD");
    await page.locator("#amount").fill("12.34");
    await choose(combo(page, "category_uid"), "Food", /Food/);
    await page.locator("#note").fill("Lunch with team");
    await form(page).getByRole("button", { name: "Save transaction" }).click();

    // Back on the list, the new row is highlighted.
    await expect(page).toHaveURL(/\/transactions(\?.*)?$/);
    const row = rowWith(page.locator("#transaction-table"), "Lunch with team");
    await expect(row).toHaveClass(/just-saved/);
    await expect(row).toContainText("Expense");
    await expect(row).toContainText("12.34");
    await expect(row).toContainText("Wallet");
    await expect(row).toContainText("Food");

    expect((await api.getBalance(wallet.uid)).balance).toBe("87.66");
    await page.goto("/balances");
    await expect(rowWith(page, "Wallet")).toContainText("87.66");
  });

  test("the form explains only the selected type (issue #279)", async ({ page, api }) => {
    await setup(api);
    const note = page.locator("#auto-adjust-note");
    await page.goto("/transactions/new?type=expense");
    await expect(note).toHaveText("Lowers the account’s balance, or raises the card’s debt.");
    await page.goto("/transactions/new?type=transfer");
    await expect(note).toHaveText("Moves the amount from the source to the destination.");
    // The exchange-rate note sits with the received amount, shown only for
    // a cross-currency transfer.
    await expect(page.locator("#fx-note")).toBeHidden();
  });

  test("a missing amount and category are shown next to the fields", async ({ page, api }) => {
    await setup(api);
    await page.goto("/transactions/new?type=expense");
    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    await form(page).getByRole("button", { name: "Save transaction" }).click();

    await expect(form(page).locator('.err[data-for="amount"]')).toHaveText("Enter an amount");
    await expect(form(page).locator('.err[data-for="category_uid"]')).toHaveText("Choose a category");
    await expect(page).toHaveURL(/\/transactions\/new/);
    expect((await api.listTransactions("?type=expense")).count).toBe(0);
  });

  test("a transfer to the same account explains how to fix it", async ({ page, api }) => {
    await setup(api);
    await page.goto("/transactions/new?type=transfer");
    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    await choose(combo(page, "to_balance_uid"), "Wallet", /Wallet/);
    await page.locator("#amount").fill("10");
    await form(page).getByRole("button", { name: "Save transaction" }).click();

    await expect(form(page).locator('.err[data-for="to_balance_uid"]')).toHaveText("Choose a different account");
  });

  test("add income and a transfer; both balances move", async ({ page, api }) => {
    const { wallet, savings } = await setup(api);

    await page.goto("/transactions/new?type=income");
    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    await page.locator("#amount").fill("1000");
    await choose(combo(page, "category_uid"), "Salary", /Salary/);
    await page.locator("#note").fill("October pay");
    await form(page).getByRole("button", { name: "Save transaction" }).click();
    await expect(rowWith(page.locator("#transaction-table"), "October pay")).toContainText("Income");

    await page.goto("/transactions/new?type=transfer");
    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    await choose(combo(page, "to_balance_uid"), "Savings", /Savings/);
    await page.locator("#amount").fill("250");
    await page.locator("#note").fill("Put some aside");
    await form(page).getByRole("button", { name: "Save transaction" }).click();
    const row = rowWith(page.locator("#transaction-table"), "Put some aside");
    await expect(row).toContainText("Transfer");
    await expect(row).toContainText(/Wallet\s*→\s*Savings/);

    expect((await api.getBalance(wallet.uid)).balance).toBe("850.00");
    expect((await api.getBalance(savings.uid)).balance).toBe("250.00");
  });

  test("edit a transaction; the balance follows the new amount", async ({ page, api }) => {
    const { wallet, food } = await setup(api);
    await api.createTransaction({
      type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "10.00", currency: "USD",
      spent_at: new Date().toISOString(), note: "Coffee",
    });
    expect((await api.getBalance(wallet.uid)).balance).toBe("90.00");

    await page.goto("/transactions");
    await rowActions(page, "Coffee", "Edit");
    await expect(page.locator("#form-title")).toContainText("Edit expense");
    await expect(page.locator("#amount")).toHaveValue("10.00");
    await page.locator("#amount").fill("4.50");
    await page.locator("#note").fill("Coffee (small)");
    await form(page).getByRole("button", { name: /Save/ }).click();

    const row = rowWith(page.locator("#transaction-table"), "Coffee (small)");
    await expect(row).toContainText("4.50");
    expect((await api.getBalance(wallet.uid)).balance).toBe("95.50");
  });

  test("delete a transaction; the balance is restored", async ({ page, api }) => {
    const { wallet, food } = await setup(api);
    await api.createTransaction({
      type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "30.00", currency: "USD",
      spent_at: new Date().toISOString(), note: "Mistake",
    });

    // Delete is on the edit page, not in the list (issue #276).
    await page.goto("/transactions");
    const row = rowWith(page.locator("#transaction-table"), "Mistake");
    await expect(row.getByRole("button", { name: "Delete" })).toHaveCount(0);
    await rowActions(page, "Mistake", "Edit");
    page.once("dialog", (d) => {
      expect(d.message()).toContain("30.00 USD");
      void d.accept();
    });
    await page.locator("#delete-btn").click();
    await expect(page).toHaveURL(/\/transactions(\?.*)?$/);
    await expect(row).toHaveCount(0);
    expect((await api.getBalance(wallet.uid)).balance).toBe("100.00");
  });

  test("the date and time fields never show two texts at once", async ({ page, api }) => {
    await setup(api);
    await page.goto("/transactions/new?type=expense");
    for (const id of ["#spent_date", "#spent_time"]) {
      const input = page.locator(id);
      const label = page.locator(`${id} + .picker-text`);
      const nativeColor = () => input.evaluate((el) => getComputedStyle(el, "::-webkit-datetime-edit").color);
      // Idle: only the formatted label, and it is not cut off (12-hour time).
      await expect(label).toBeVisible();
      expect(await nativeColor()).toBe("rgba(0, 0, 0, 0)");
      expect(await label.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
      // Editing: only the browser's own text.
      await input.focus();
      await expect(label).toBeHidden();
      expect(await nativeColor()).not.toBe("rgba(0, 0, 0, 0)");
      await input.blur();
      await expect(label).toBeVisible();
    }
  });

  test("on a desktop the date and time are typed, without a picker", async ({ page, api }) => {
    const { wallet, food } = await setup(api);
    await page.addInitScript(() => {
      const w = window as unknown as { pickerCalls: number };
      w.pickerCalls = 0;
      HTMLInputElement.prototype.showPicker = () => { w.pickerCalls++; };
    });
    await page.goto("/transactions/new?type=expense");
    const date = page.locator("#spent_date");
    const time = page.locator("#spent_time");
    await date.click({ position: { x: 16, y: 16 } }); // the first part (month)
    await page.keyboard.type("03152026");
    await time.click({ position: { x: 16, y: 16 } }); // the hour
    await page.keyboard.type("0945PM");
    await expect(date).toHaveValue("2026-03-15");
    await expect(time).toHaveValue("21:45");
    // The browser's own shortcuts for the picker are off too.
    const blocked = await date.evaluate((el) => [{ key: " " }, { key: "F4" }, { key: "ArrowDown", altKey: true }, { key: "ArrowDown" }]
      .map((k) => !el.dispatchEvent(new KeyboardEvent("keydown", { ...k, bubbles: true, cancelable: true }))));
    expect(blocked).toEqual([true, true, true, false]);
    expect(await page.evaluate(() => (window as unknown as { pickerCalls: number }).pickerCalls)).toBe(0);

    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    await page.locator("#amount").fill("5");
    await choose(combo(page, "category_uid"), "Food", /Food/);
    await form(page).getByRole("button", { name: "Save transaction" }).click();
    await expect.poll(async () => (await api.getBalance(wallet.uid)).balance).toBe("95.00");
    const { transactions } = await api.listTransactions(`?category_uid=${food.uid}`);
    expect(new Date((transactions[0] as unknown as { spent_at: string }).spent_at).toISOString()).toBe("2026-03-15T21:45:00.000Z");
  });

  test("the list is grouped by day with each day's spent total", async ({ page, api }) => {
    const { wallet, food, salary } = await setup(api);
    // Noon UTC (the tests' time zone) on two days of what the page takes for
    // the current year. In the past, so that the balances' opening rows, dated
    // today, never fall in the range.
    const year = 2025;
    await page.clock.setFixedTime(new Date(Date.UTC(year, 5, 15, 12)));
    const day = (m: number, d: number, h = 12) => new Date(Date.UTC(year, m - 1, d, h)).toISOString();
    await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "5.00", currency: "USD", spent_at: day(1, 3), note: "Bagel" });
    await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "7.25", currency: "USD", spent_at: day(1, 3, 13), note: "Soup" });
    await api.createTransaction({ type: "income", balance_uid: wallet.uid, category_uid: salary.uid, amount: "40.00", currency: "USD", spent_at: day(1, 2), note: "Refund" });

    await page.goto(`/transactions?from=${year}-01-01&to=${year}-01-31`);
    const table = page.locator("#transaction-table");
    const heads = table.locator("tr.day-head");
    await expect(heads).toHaveCount(2);
    await expect(heads.nth(0)).toContainText(/\w{3} 3 Jan/);
    await expect(heads.nth(0)).toContainText("Spent −12.25");
    await expect(heads.nth(1)).toContainText(/\w{3} 2 Jan/);
    await expect(heads.nth(1)).not.toContainText("Spent"); // income only
    // Rows show only the time; the date is in the heading.
    await expect(rowWith(table, "Bagel").locator("td.time")).toHaveText("12:00 PM");
  });

  test("search and type filter narrow the list and stay in the URL", async ({ page, api }) => {
    const { wallet, food, salary } = await setup(api);
    const now = new Date().toISOString();
    await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "5.00", currency: "USD", spent_at: now, note: "Bagel" });
    await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "7.00", currency: "USD", spent_at: now, note: "Pizza night" });
    await api.createTransaction({ type: "income", balance_uid: wallet.uid, category_uid: salary.uid, amount: "40.00", currency: "USD", spent_at: now, note: "Pizza refund" });

    const table = page.locator("#transaction-table");
    await page.goto("/transactions");
    await expect(rowWith(table, "Bagel")).toBeVisible();

    // Filters apply on change: search after a pause in typing, the rest at once.
    await page.locator("#filter-q").fill("pizza");
    await expect(page).toHaveURL(/[?&]q=pizza/);
    await expect(rowWith(table, "Pizza night")).toBeVisible();
    await expect(rowWith(table, "Pizza refund")).toBeVisible();
    await expect(rowWith(table, "Bagel")).toHaveCount(0);

    await page.locator("#filter-type").selectOption("income");
    await expect(page).toHaveURL(/[?&]type=income/);
    await expect(rowWith(table, "Pizza refund")).toBeVisible();
    await expect(rowWith(table, "Pizza night")).toHaveCount(0);

    // The filters survive a reload.
    await page.reload();
    await expect(page.locator("#filter-q")).toHaveValue("pizza");
    await expect(rowWith(table, "Pizza refund")).toBeVisible();
    await expect(rowWith(table, "Pizza night")).toHaveCount(0);
  });

  test("an empty period says so and offers all dates (issue #395)", async ({ page, api }) => {
    const { wallet, food } = await setup(api);
    await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "5.00", currency: "USD", spent_at: "2026-01-15T12:00:00Z", note: "Bagel" });
    const status = page.locator("#list-status");
    const allDates = page.getByRole("button", { name: "Show all dates" });

    await page.goto("/transactions?from=2020-02-01&to=2020-02-29&type=expense");
    await expect(status).toHaveText("No Expense transactions during this period.");
    await page.locator("#filter-type").selectOption("");
    await expect(status).toHaveText("No transactions during this period.");

    // All dates: the earlier transaction shows, the type stays.
    await page.locator("#filter-type").selectOption("expense");
    await allDates.click();
    await expect(rowWith(page.locator("#transaction-table"), "Bagel")).toBeVisible();
    await expect(page).toHaveURL(/\/transactions\?type=expense$/);
    await expect(status).toBeFocused();
    await expect(allDates).toBeHidden();

    // The choice is remembered: the list no longer opens on this month.
    await page.goto("/transactions");
    await expect(rowWith(page.locator("#transaction-table"), "Bagel")).toBeVisible();
    await expect(page.locator("#filter-from")).toHaveValue("");
    await expect(page.locator("#filter-to")).toHaveValue("");

    // Only the type matches nothing: there are no dates to drop.
    await page.locator("#filter-type").selectOption("transfer");
    await expect(status).toHaveText("No Transfer transactions.");
    await expect(allDates).toBeHidden();
  });

  test("an account without transactions says so, whatever the dates (issue #395)", async ({ page, account: _account }) => {
    for (const query of ["", "?from=2020-02-01&to=2020-02-29", "?from=2020-02-01", "?type=expense"]) {
      await page.goto("/transactions" + query);
      await expect(page.locator("#list-status")).toHaveText("No transactions yet.");
      await expect(page.getByRole("button", { name: "Show all dates" })).toBeHidden();
    }
  });

  test("repay a debt with close account; the card is paid off and hidden", async ({ page, api }) => {
    const { wallet } = await setup(api);
    const card = await api.createBalance({ name: "Old card", type: "credit_card", currency: "USD", debt: "40.00", limit: "500" });

    await page.goto("/transactions/new?type=repay_debt");
    await expect(page.locator("#close-field")).toBeVisible();
    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    await choose(combo(page, "to_balance_uid"), "Old card", /Old card/);
    // Ticking the box fills in the principal with the remaining debt.
    await page.getByLabel("Last repayment: close this account").check();
    await expect(page.locator("#amount")).toHaveValue("40.00");
    await page.locator("#note").fill("Closing the old card");
    await form(page).getByRole("button", { name: "Save transaction" }).click();

    const row = rowWith(page.locator("#transaction-table"), "Closing the old card");
    await expect(row).toContainText("Repay Debt");
    await expect(row).toContainText("account closed");
    const closed = (await api.getBalance(card.uid)) as { debt?: string; hidden?: boolean };
    expect(closed.debt).toBe("0.00");
    expect(closed.hidden).toBe(true);
    expect((await api.getBalance(wallet.uid)).balance).toBe("60.00");

    // The box is only offered for a debt repayment.
    await page.goto("/transactions/new?type=transfer");
    await expect(page.locator("#close-field")).toBeHidden();
  });

  test("browser back and forward move between the list and the form", async ({ page, api }) => {
    await setup(api);
    await page.goto("/transactions");
    await page.getByRole("link", { name: "+ Add transaction" }).click();
    await expect(page).toHaveURL(/\/transactions\/new$/);
    await page.goBack();
    await expect(page).toHaveURL(/\/transactions(\?.*)?$/);
    await expect(page.getByRole("heading", { name: "Transactions" })).toBeVisible();
    await page.goForward();
    await expect(page.getByRole("heading", { name: "What kind of transaction?" })).toBeVisible();
  });
  test("row actions: one menu with Edit and Share, usable from the keyboard", async ({ page, api }) => {
    const { wallet, food } = await setup(api);
    await api.createTransaction({
      type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "8.00", currency: "USD",
      spent_at: new Date().toISOString(), note: "Tea",
    });
    await page.goto("/transactions");
    const trigger = rowWith(page.locator("#transaction-table"), "Tea").getByRole("button", { name: /^Actions for/ });
    await expect(trigger).toHaveAttribute("aria-expanded", "false");
    await trigger.focus();
    await page.keyboard.press("Enter");
    const menu = page.getByRole("menu");
    await expect(menu).toBeVisible();
    await expect(trigger).toHaveAttribute("aria-expanded", "true");
    await expect(menu.getByRole("menuitem")).toHaveText(["Edit", "Share"]);
    await expect(menu.getByRole("menuitem", { name: "Edit" })).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(menu.getByRole("menuitem", { name: "Share" })).toBeFocused();
    // Escape closes the menu only (the list stays) and returns focus.
    await page.keyboard.press("Escape");
    await expect(menu).toBeHidden();
    await expect(trigger).toBeFocused();
    await expect(page).toHaveURL(/\/transactions(\?.*)?$/);
    // A click elsewhere closes it too.
    await trigger.click();
    await expect(menu).toBeVisible();
    await page.locator("h1, h2").first().click();
    await expect(menu).toBeHidden();
  });

  // Issue #276: at common desktop widths the actions column stays inside the
  // table (nothing clipped by the card), and stays narrow.
  for (const width of [1280, 1360, 1440]) {
    test(`row actions fit inside the table at ${width}px`, async ({ page, api }) => {
      const set = await api.createBalance({ name: "SET50 Index Fund", currency: "THB", balance: "1000.00" });
      const kb = await api.createBalance({ name: "KBank Savings", currency: "THB", balance: "5000.00" });
      const food = await api.createCategory({ name: "Food", type: "expense" });
      const now = new Date().toISOString();
      await api.createTransaction({
        type: "expense", balance_uid: set.uid, category_uid: food.uid, amount: "1234567.89", currency: "THB",
        spent_at: now, note: "A fairly long note about a dinner with the whole team after the quarterly review",
      });
      await api.createTransaction({ type: "transfer", balance_uid: kb.uid, to_balance_uid: set.uid, amount: "250.00", currency: "THB", spent_at: now, note: "Monthly top-up" });

      await page.setViewportSize({ width, height: 900 });
      await page.goto("/transactions");
      const table = page.locator("#transaction-table");
      await expect(rowWith(table, "Monthly top-up")).toBeVisible();
      const wrap = await page.locator("#view-transactions .table-wrap").boundingBox();
      const cells = table.locator("tbody td.actions-cell");
      expect(await cells.count()).toBeGreaterThanOrEqual(2);
      for (const c of await cells.all()) {
        const btn = await c.getByRole("button", { name: /^Actions for/ }).boundingBox();
        const cell = await c.boundingBox();
        expect(btn!.x + btn!.width).toBeLessThanOrEqual(wrap!.x + wrap!.width + 0.5);
        expect(cell!.width).toBeLessThan(60);
      }
      // No sideways scrolling inside the card.
      const overflow = await page.locator("#view-transactions .table-wrap").evaluate((el) => el.scrollWidth - el.clientWidth);
      expect(overflow).toBeLessThanOrEqual(0);
    });
  }

  // Issues #280 and #281: − for money out, + for money in, no sign when money
  // only moves; beginning balances and adjustments are the quietest rows.
  test("amounts show their direction and setup rows are quiet", async ({ page, api }) => {
    const { wallet, savings, food, salary } = await setup(api);
    await api.createBalance({ name: "Overdrawn", currency: "USD", balance: "-5.00" });
    const spent_at = new Date().toISOString();
    const common = { balance_uid: wallet.uid, currency: "USD", spent_at };
    await api.createTransaction({ ...common, type: "expense", category_uid: food.uid, amount: "12.50", note: "Sandwich" });
    await api.createTransaction({ ...common, type: "income", category_uid: salary.uid, amount: "40.00", note: "Payday" });
    await api.createTransaction({ ...common, type: "transfer", to_balance_uid: savings.uid, amount: "7.00", note: "Put aside" });
    const fund = await api.createBalance({ name: "Fund", type: "other_asset", currency: "USD", balance: "50.00" });
    await api.createTransaction({ ...common, type: "return_on_investment", to_balance_uid: fund.uid, category_uid: salary.uid, amount: "3.00", note: "Dividend" });
    // Editing a balance records an adjustment: Jar up by 5, Tin down by 6.
    for (const [name, balance] of [["Jar", "15.00"], ["Tin", "4.00"]]) {
      const b = await api.createBalance({ name, currency: "USD", balance: "10.00" });
      const url = `/api/balances/${b.uid}`;
      const { version } = await (await page.request.get(url)).json();
      const res = await page.request.put(url, { data: { name, type: "payment_account", currency: "USD", balance, version } });
      expect(res.status(), await res.text()).toBe(200);
    }
    // Savings started at zero; "decrease" must not make that −0.00.
    const begun = (await api.listTransactions("?type=beginning_balance")).transactions as (Transaction & { balance_uid: string; spent_at: string; version: number })[];
    const zero = begun.find((t) => t.balance_uid === savings.uid)!;
    const put = await page.request.put(`/api/transactions/${zero.uid}`, {
      data: { amount: "0", currency: "USD", balance_uid: savings.uid, spent_at: zero.spent_at, adjustment_direction: "decrease", version: zero.version },
    });
    expect(put.status(), await put.text()).toBe(200);

    await page.goto("/transactions");
    const table = page.locator("#transaction-table");
    const amount = (text: string) => rowWith(table, text).locator("td.num");
    await expect(amount("Sandwich")).toHaveText("−12.50");
    await expect(amount("Payday")).toHaveText("+40.00");
    await expect(amount("Put aside")).toHaveText("7.00");
    await expect(amount("Dividend")).toHaveText("+3.00");
    const setupRows = table.locator("tbody tr.setup-row");
    const adjustments = setupRows.filter({ hasText: "Balance Adjustment" });
    await expect(adjustments).toHaveCount(2);
    await expect(adjustments.filter({ hasText: "Jar" }).locator("td.num")).toHaveText("+5.00");
    await expect(adjustments.filter({ hasText: "Tin" }).locator("td.num")).toHaveText("−6.00");
    const begin = setupRows.filter({ hasText: "Beginning Balance" });
    await expect(begin).toHaveCount(6);
    await expect(begin.filter({ hasText: "Savings" }).locator("td.num")).toHaveText("0.00");
    await expect(begin.filter({ hasText: "Wallet" }).locator("td.num")).toHaveText("100.00");
    await expect(begin.filter({ hasText: "Overdrawn" }).locator("td.num")).toHaveText("−5.00");
    const typeCell = begin.filter({ hasText: "Wallet" }).locator("td.type");
    await expect(typeCell).toHaveCSS("font-weight", "400");
    await expect(typeCell).toHaveCSS("color", "rgb(107, 114, 128)"); // --muted
    await expect(page.locator("#totals")).toContainText("Spent −12.50");
    await expect(page.locator("#totals")).toContainText("Received +43.00");
    // Phone cards have bold amounts, but not on setup rows.
    const desktop = page.viewportSize()!;
    await page.setViewportSize({ width: 390, height: 800 });
    await expect(amount("Sandwich")).toHaveCSS("font-weight", "600");
    await expect(begin.filter({ hasText: "Wallet" }).locator("td.num")).toHaveCSS("font-weight", "400");
    await page.setViewportSize(desktop);

    await page.goto(`/balances/${wallet.uid}`);
    const statement = page.locator("#bd-table");
    await expect(rowWith(statement, "Sandwich").locator("td.num").nth(1)).toHaveText("−12.50");
    await expect(rowWith(statement, "Payday").locator("td.num").nth(0)).toHaveText("+40.00");
    // The effect on this balance: a transfer out has a minus here.
    await expect(rowWith(statement, "Put aside").locator("td.num").nth(1)).toHaveText("−7.00");
    await expect(statement.locator("tbody tr.setup-row td.num").nth(0)).toHaveText("100.00");
  });
});
