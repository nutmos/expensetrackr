import { test, expect, choose, rowWith, type Api } from "./fixtures";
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

  test("a missing amount and category are shown next to the fields", async ({ page, api }) => {
    await setup(api);
    await page.goto("/transactions/new?type=expense");
    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    await form(page).getByRole("button", { name: "Save transaction" }).click();

    await expect(form(page).locator('.err[data-for="amount"]')).not.toBeEmpty();
    await expect(page).toHaveURL(/\/transactions\/new/);
    expect((await api.listTransactions("?type=expense")).count).toBe(0);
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
    await rowWith(page.locator("#transaction-table"), "Coffee").getByRole("link", { name: "Edit" }).click();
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

    await page.goto("/transactions");
    const row = rowWith(page.locator("#transaction-table"), "Mistake");
    page.once("dialog", (d) => {
      expect(d.message()).toContain("30.00 USD");
      void d.accept();
    });
    await row.getByRole("button", { name: "Delete" }).click();
    await expect(row).toHaveCount(0);
    expect((await api.getBalance(wallet.uid)).balance).toBe("100.00");
  });

  test("the list is grouped by day with each day's spent total", async ({ page, api }) => {
    const { wallet, food, salary } = await setup(api);
    // Noon UTC (the tests' time zone) on two days of the current year.
    const year = new Date().getUTCFullYear();
    const day = (m: number, d: number, h = 12) => new Date(Date.UTC(year, m - 1, d, h)).toISOString();
    await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "5.00", currency: "USD", spent_at: day(1, 3), note: "Bagel" });
    await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "7.25", currency: "USD", spent_at: day(1, 3, 13), note: "Soup" });
    await api.createTransaction({ type: "income", balance_uid: wallet.uid, category_uid: salary.uid, amount: "40.00", currency: "USD", spent_at: day(1, 2), note: "Refund" });

    await page.goto(`/transactions?from=${year}-01-01&to=${year}-01-31`);
    const table = page.locator("#transaction-table");
    const heads = table.locator("tr.day-head");
    await expect(heads).toHaveCount(2);
    await expect(heads.nth(0)).toContainText(/\w{3} 3 Jan/);
    await expect(heads.nth(0)).toContainText("Spent 12.25");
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
});
