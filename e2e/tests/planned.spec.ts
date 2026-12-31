// Planning a transaction from the form (issue #403, docs/planned-transactions.md).
import { test, expect, choose, type Api, type Transaction } from "./fixtures";
import type { Page } from "@playwright/test";

type Planned = Transaction & { status: string; auto_post: boolean; version: number };

const DAY = 24 * 60 * 60 * 1000;
const inDays = (n: number) => new Date(Date.now() + n * DAY).toISOString();
const dateInDays = (n: number) => inDays(n).slice(0, 10); // the tests' time zone is UTC

const combo = (page: Page, id: string) => page.locator(`#cb-${id}-input`);
const planned = (page: Page) => page.getByRole("checkbox", { name: "Planned" });
const choice = (page: Page) => page.getByRole("group", { name: "On the date" });
const auto = (page: Page) => choice(page).getByRole("radio", { name: "Post automatically" });
const manual = (page: Page) => choice(page).getByRole("radio", { name: "I’ll confirm it" });
const note = (page: Page) => page.locator("#auto-adjust-note");
const flash = (page: Page) => page.locator("#flash-transactions");

async function setup(api: Api) {
  const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "100.00" });
  const rent = await api.createCategory({ name: "Rent", type: "expense" });
  const create = (extra: Record<string, unknown>) => api.createTransaction({
    type: "expense", balance_uid: wallet.uid, category_uid: rent.uid, amount: "40.00", currency: "USD", ...extra,
  });
  return { wallet, rent, create };
}

async function fillExpense(page: Page) {
  await page.goto("/transactions/new?type=expense");
  await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
  await page.locator("#amount").fill("40");
  await choose(combo(page, "category_uid"), "Rent", /Rent/);
}

const save = (page: Page) => page.getByRole("button", { name: /^Save/ }).click();

async function plannedRows(api: Api) {
  return (await api.listTransactions("?status=planned")).transactions as Planned[];
}
async function getTx(page: Page, uid: string) {
  return (await (await page.request.get(`/api/transactions/${uid}`)).json()) as Planned;
}

test.describe("planned transactions", () => {
  test("a future date saves as planned; the balance stays the same", async ({ page, api }) => {
    const { wallet } = await setup(api);
    await fillExpense(page);
    await expect(planned(page)).toBeHidden(); // dated now
    await page.locator("#spent_date").fill(dateInDays(10));

    await expect(planned(page)).toBeChecked();
    await expect(auto(page)).toBeChecked();
    await expect(note(page)).toHaveText(/^Planned: the balances move on \d\d \w{3} \d{4} .+, not when you save\. Lowers/);
    await save(page);

    await expect(flash(page)).toHaveText(/^Saved as planned: 40\.00 USD \(Expense\), .+ It is listed under Planned until it is posted\. Show planned$/);
    expect(await plannedRows(api)).toMatchObject([{ amount: "40.00", status: "planned", auto_post: true }]);
    expect((await api.getBalance(wallet.uid)).balance).toBe("100.00");
  });

  test("“I’ll confirm it” is saved", async ({ page, api }) => {
    const { wallet } = await setup(api);
    await fillExpense(page);
    await page.locator("#spent_date").fill(dateInDays(10));
    await manual(page).check();
    await expect(note(page)).toContainText("the balances move once you confirm it");
    await save(page);

    await expect(flash(page)).toContainText("It is listed under Planned until you confirm it.");
    expect(await plannedRows(api)).toMatchObject([{ status: "planned", auto_post: false }]);
    expect((await api.getBalance(wallet.uid)).balance).toBe("100.00");
  });

  test("switched off for a future date, it is recorded now", async ({ page, api }) => {
    const { wallet } = await setup(api);
    await fillExpense(page);
    await page.locator("#spent_date").fill(dateInDays(10));
    await planned(page).uncheck();
    await expect(choice(page)).toBeHidden();
    await expect(note(page)).toContainText("Not planned: the balances move when you save");
    // The choice made by hand survives another change of date.
    await page.locator("#spent_date").fill(dateInDays(11));
    await expect(planned(page)).not.toBeChecked();
    await save(page);

    await expect(flash(page)).toHaveText("Saved 40.00 USD (Expense).");
    expect(await plannedRows(api)).toEqual([]);
    expect((await api.getBalance(wallet.uid)).balance).toBe("60.00");
  });

  test("moving the date back to the past records it, and says so", async ({ page, api }) => {
    const { wallet } = await setup(api);
    await fillExpense(page);
    await page.locator("#spent_date").fill(dateInDays(10));
    await expect(planned(page)).toBeChecked();
    await page.locator("#spent_date").fill(dateInDays(-2));
    await expect(planned(page)).toBeHidden();
    await expect(note(page)).toContainText("Not planned, because the date is no longer in the future: the balances move when you save.");
    await save(page);

    await expect(flash(page)).toHaveText("Saved 40.00 USD (Expense).");
    expect(await plannedRows(api)).toEqual([]);
    expect((await api.getBalance(wallet.uid)).balance).toBe("60.00");
  });

  test("later today can be planned but does not start that way", async ({ page, api }) => {
    await setup(api);
    const noon = new Date();
    noon.setUTCHours(12, 0, 0, 0);
    await page.clock.setFixedTime(noon);
    await page.goto("/transactions/new?type=expense");
    await expect(planned(page)).toBeHidden();
    await page.locator("#spent_time").fill("18:00");
    await expect(planned(page)).toBeVisible();
    await expect(planned(page)).not.toBeChecked();
    await planned(page).check();
    await expect(auto(page)).toBeChecked();
    await page.getByRole("button", { name: "Set date and time to now" }).click();
    await expect(planned(page)).toBeHidden();
  });

  test("editing keeps the status; the choice can be changed", async ({ page, api }) => {
    const { wallet, create } = await setup(api);
    const tx = await create({ status: "planned", spent_at: inDays(5), note: "Rent" });
    await page.goto(`/transactions/${tx.uid}/edit`);
    await expect(planned(page)).toBeChecked();
    await expect(auto(page)).toBeChecked();
    await page.locator("#note").fill("Rent for March");
    await save(page);
    await expect(flash(page)).toContainText("Saved as planned");
    expect(await getTx(page, tx.uid)).toMatchObject({ status: "planned", auto_post: true, note: "Rent for March" });

    await page.goto(`/transactions/${tx.uid}/edit`);
    await manual(page).check();
    await save(page);
    await expect(flash(page)).toContainText("until you confirm it");
    expect(await getTx(page, tx.uid)).toMatchObject({ status: "planned", auto_post: false });

    await page.goto(`/transactions/${tx.uid}/edit`);
    await expect(manual(page)).toBeChecked();
    expect((await api.getBalance(wallet.uid)).balance).toBe("100.00");
  });

  test("a planned one past its date stays planned until it is switched off", async ({ page, api }) => {
    const { wallet, create } = await setup(api);
    const tx = await create({ status: "planned", auto_post: false, spent_at: inDays(-3) });
    await page.goto(`/transactions/${tx.uid}/edit`);
    await expect(planned(page)).toBeChecked();
    await expect(manual(page)).toBeChecked();
    await auto(page).check();
    await expect(note(page)).toContainText("its date has passed, so the balances move shortly after you save");
    await manual(page).check();
    await page.locator("#spent_date").fill(dateInDays(-1));
    await expect(planned(page)).toBeChecked();
    await save(page);
    await expect(flash(page)).toContainText("Saved as planned");
    expect(await getTx(page, tx.uid)).toMatchObject({ status: "planned", auto_post: false });

    await page.goto(`/transactions/${tx.uid}/edit`);
    await planned(page).uncheck();
    await expect(note(page)).toContainText("No longer planned: the balances move when you save.");
    await save(page);
    await expect(flash(page)).toHaveText("Recorded 40.00 USD (Expense).");
    expect(await getTx(page, tx.uid)).toMatchObject({ status: "posted", auto_post: false });
    expect((await api.getBalance(wallet.uid)).balance).toBe("60.00");
  });

  test("a recorded one never turns planned by itself, only by hand", async ({ page, api }) => {
    const { wallet, create } = await setup(api);
    const tx = await create({ spent_at: inDays(-1) });
    expect((await api.getBalance(wallet.uid)).balance).toBe("60.00");
    await page.goto(`/transactions/${tx.uid}/edit`);
    await expect(planned(page)).toBeHidden();
    await page.locator("#spent_date").fill(dateInDays(5));
    await expect(planned(page)).toBeVisible();
    await expect(planned(page)).not.toBeChecked();
    await planned(page).check();
    await expect(note(page)).toContainText("Saving reverses what it already did to them.");
    await save(page);
    await expect(flash(page)).toContainText("Saved as planned");
    expect((await api.getBalance(wallet.uid)).balance).toBe("100.00");
  });

  test("balance adjustments and beginning balances cannot be planned", async ({ page, api }) => {
    const { wallet } = await setup(api);
    const { balance, version } = (await api.getBalance(wallet.uid)) as unknown as { balance: string; version: number };
    expect(balance).toBe("100.00");
    const res = await page.request.put(`/api/balances/${wallet.uid}`, {
      data: { name: "Wallet", type: "payment_account", currency: "USD", balance: "90.00" }, headers: { "If-Match": `"${version}"` },
    });
    expect(res.status(), await res.text()).toBe(200);
    const { transactions } = await api.listTransactions();
    expect(transactions.map((t) => t.type).sort()).toEqual(["balance_adjustment", "beginning_balance"]);
    for (const tx of transactions) {
      await page.goto(`/transactions/${tx.uid}/edit`);
      await page.locator("#spent_date").fill(dateInDays(5));
      await expect(page.locator("#spent-at-preview")).toContainText("(was");
      await expect(planned(page)).toBeHidden();
      await expect(note(page)).toHaveText("Editing it moves its balance by the difference.");
    }
  });

  test("a planned transfer's estimated rate is not sent as a manual one", async ({ page, api }) => {
    await api.createBalance({ name: "Wallet", currency: "USD", balance: "100.00" });
    await api.createBalance({ name: "Euros", currency: "EUR", balance: "0.00" });
    const date = dateInDays(10);
    await page.route("**/api/exchange-rates?*", (route) => route.fulfill({ json: { from: "USD", to: "EUR", rate: "0.9", date, source: "frankfurter" } }));
    // The test server has no rates: look at what the form sends.
    const bodies: Record<string, unknown>[] = [];
    await page.route("**/api/transactions", (route) => {
      if (route.request().method() !== "POST") return route.fallback();
      bodies.push(route.request().postDataJSON());
      return route.fulfill({ status: 503, json: { error: "no rate" } });
    });
    await page.goto("/transactions/new?type=transfer");
    await choose(combo(page, "balance_uid"), "Wallet", /Wallet/);
    await choose(combo(page, "to_balance_uid"), "Euros", /Euros/);
    await page.locator("#amount").fill("10");
    await expect(page.locator("#to_amount")).toHaveValue("9.00");
    await expect(page.locator("#fx-planned")).toBeHidden();
    await page.locator("#spent_date").fill(date);
    await expect(page.locator("#fx-planned")).toContainText("this is an estimate");
    await expect(page.locator("#to_amount")).toHaveValue("9.00");
    await save(page);
    await expect(page.locator("#form-status")).toHaveText("no rate");
    expect(bodies[0]).toMatchObject({ status: "planned", auto_post: true });
    expect(bodies[0]).not.toHaveProperty("to_amount");

    // An amount typed by the user is theirs.
    await page.locator("#to_amount").fill("8.50");
    await save(page);
    await expect.poll(() => bodies.length).toBe(2);
    expect(bodies[1]).toMatchObject({ status: "planned", to_amount: "8.50" });
  });

  test("works from the keyboard", async ({ page, api }) => {
    await setup(api);
    await fillExpense(page);
    await page.locator("#spent_date").fill(dateInDays(10));
    await page.getByRole("button", { name: "Set date and time to now" }).focus();
    await page.keyboard.press("Tab");
    await expect(planned(page)).toBeFocused();
    await expect(planned(page)).toHaveAccessibleDescription(/has not happened yet/);
    await page.keyboard.press("Space");
    await expect(planned(page)).not.toBeChecked();
    await expect(choice(page)).toBeHidden();
    await page.keyboard.press("Space");
    await page.keyboard.press("Tab");
    await expect(auto(page)).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(manual(page)).toBeChecked();
    await page.keyboard.press("Enter");
    await expect(flash(page)).toContainText("Saved as planned");
    expect(await plannedRows(api)).toMatchObject([{ auto_post: false }]);
  });

  test("the switch and the choice fit a phone @mobile", async ({ page, api, isMobile }) => {
    await setup(api);
    await fillExpense(page);
    await page.locator("#spent_date").fill(dateInDays(10));
    await expect(planned(page)).toBeChecked();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow).toBeLessThanOrEqual(0);
    const label = choice(page).locator("label").filter({ hasText: "I’ll confirm it" });
    if (isMobile) expect((await label.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await label.click();
    await expect(manual(page)).toBeChecked();
    await save(page);
    await expect(flash(page)).toContainText("Saved as planned");
    expect(await plannedRows(api)).toMatchObject([{ auto_post: false }]);
  });
});

test.describe("planned transactions in another time zone", () => {
  test.use({ timezoneId: "Asia/Bangkok" });

  test("“after today” is the device's day", async ({ page, api }) => {
    await setup(api);
    const evening = new Date(); // 20:00 UTC is 03:00 the next day in Bangkok
    evening.setUTCHours(20, 0, 0, 0);
    await page.clock.setFixedTime(evening);
    const day = (n: number) => new Date(evening.getTime() + n * DAY).toISOString().slice(0, 10);
    await page.goto("/transactions/new?type=expense");
    await expect(page.locator("#spent_date")).toHaveValue(day(1));
    await page.locator("#spent_time").fill("23:00");
    await expect(planned(page)).toBeVisible();
    await expect(planned(page)).not.toBeChecked(); // still today there
    await page.locator("#spent_date").fill(day(2));
    await expect(planned(page)).toBeChecked();
  });
});
