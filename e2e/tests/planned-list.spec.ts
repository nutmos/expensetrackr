// The Planned view of the transactions list and Confirm (issue #405,
// docs/planned-transactions.md). Rows past their date are manual ones: the
// server posts the automatic ones by itself.
import { test, expect, rowWith, type Api, type Transaction } from "./fixtures";
import type { Page } from "@playwright/test";

type Planned = Transaction & { status: string; auto_post: boolean; version: number; spent_at: string; balance_uid: string; category_uid: string };

const DAY = 24 * 60 * 60 * 1000;
const inDays = (n: number) => new Date(Date.now() + n * DAY).toISOString();
const dateInDays = (n: number) => inDays(n).slice(0, 10); // the tests' time zone is UTC

const table = (page: Page) => page.locator("#transaction-table");
const rows = (page: Page) => table(page).locator("tbody tr:not(.day-head)");
const row = (page: Page, text: string) => rowWith(table(page), text);
const totals = (page: Page) => page.locator("#totals");
const flash = (page: Page) => page.locator("#flash-transactions");
const views = (page: Page) => page.getByRole("navigation", { name: "Recorded or planned" });
const recordedLink = (page: Page) => views(page).getByRole("link", { name: "Recorded" });
const plannedLink = (page: Page) => views(page).getByRole("link", { name: /^Planned/ });
const dialog = (page: Page) => page.getByRole("dialog", { name: "Confirm transaction?" });
const day = (page: Page) => dialog(page).getByLabel("Date it happened");
const submit = (page: Page) => dialog(page).getByRole("button", { name: "Confirm" }).click();

async function setup(api: Api) {
  const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "100.00" });
  const rent = await api.createCategory({ name: "Rent", type: "expense" });
  const create = (extra: Record<string, unknown>) => api.createTransaction({
    type: "expense", balance_uid: wallet.uid, category_uid: rent.uid, amount: "40.00", currency: "USD", ...extra,
  }) as Promise<Planned>;
  const plan = (note: string, days: number, extra: Record<string, unknown> = {}) =>
    create({ status: "planned", auto_post: false, spent_at: inDays(days), note, ...extra });
  const balance = async () => (await api.getBalance(wallet.uid)).balance;
  return { wallet, rent, create, plan, balance };
}

async function getTx(page: Page, uid: string) {
  return (await (await page.request.get(`/api/transactions/${uid}`)).json()) as Planned;
}
async function putNote(page: Page, tx: Planned, note: string) {
  const { type, amount, currency, balance_uid, category_uid, spent_at } = tx;
  const res = await page.request.put(`/api/transactions/${tx.uid}`, { data: { type, amount, currency, balance_uid, category_uid, spent_at, note }, headers: { "If-Match": `"${tx.version}"` } });
  expect(res.status(), await res.text()).toBe(200);
}
async function openConfirm(page: Page, note: string) {
  await row(page, note).getByRole("button", { name: /^Actions for/ }).click();
  await page.getByRole("menuitem", { name: "Confirm" }).click();
  await expect(dialog(page)).toBeVisible();
}

test.describe("planned list", () => {
  test("planned ones have their own list and totals; confirming moves one to Recorded", async ({ page, api }) => {
    const { create, plan, balance } = await setup(api);
    await create({ spent_at: inDays(0), note: "Lunch", amount: "10.00" });
    const tx = await plan("Rent", 0, { spent_at: new Date(Date.now() - 60_000).toISOString() });

    await page.goto("/transactions");
    await expect(row(page, "Lunch")).toBeVisible();
    await expect(rows(page).filter({ hasText: "40.00" })).toHaveCount(0);
    await expect(table(page).getByRole("columnheader", { name: "Posting" })).toBeHidden();
    await expect(totals(page)).toContainText("Totals of the loaded rows");
    await expect(totals(page)).toContainText("Spent −10.00");

    await plannedLink(page).click();
    await expect(page).toHaveURL(/\/transactions\?status=planned$/);
    await expect(plannedLink(page)).toHaveAttribute("aria-current", "page");
    await expect(rows(page)).toHaveCount(1);
    await expect(page.locator("#list-status")).toHaveText("1 planned transaction, soonest first.");
    await expect(totals(page)).toContainText("Planned totals, not recorded yet");
    await expect(totals(page)).toContainText("Planned spending −40.00");
    expect(await balance()).toBe("90.00");

    await openConfirm(page, "Rent");
    await expect(dialog(page)).toContainText("40.00 USD (Expense) · Wallet · “Rent”, planned for");
    await submit(page);
    await expect(dialog(page)).toBeHidden();
    await expect(flash(page)).toHaveText(/^Confirmed 40\.00 USD \(Expense\), .+ It is now under Recorded\.$/);
    await expect(flash(page)).toBeFocused();
    await expect(rows(page)).toHaveCount(0);
    await expect(page.locator("#list-status")).toContainText("Nothing planned.");
    await expect(totals(page)).toBeEmpty();
    expect(await balance()).toBe("50.00");
    expect(await getTx(page, tx.uid)).toMatchObject({ status: "posted", spent_at: tx.spent_at }); // its own time

    await recordedLink(page).click();
    await expect(rows(page).filter({ hasText: "40.00" })).toHaveCount(1);
    await expect(totals(page)).toContainText("Spent −50.00");
  });

  test("past ones are on top, marked in words; the rest soonest first", async ({ page, api }) => {
    const { plan } = await setup(api);
    await plan("Next month", 40);
    await plan("Tomorrow", 1, { auto_post: true });
    await plan("Two weeks late", -14);
    await plan("One day late", -1);
    // An automatic one that the server could not post (made up: the server
    // of the tests would post it).
    await page.route("**/api/transactions?*status=planned*", async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      for (const t of body.transactions) if (t.note === "One day late") t.auto_post = true;
      await route.fulfill({ response: res, json: body });
    });

    await page.goto("/transactions");
    await expect(plannedLink(page)).toHaveAccessibleName("Planned 2 past their date");
    await plannedLink(page).click();
    await expect(table(page).locator("td.note")).toHaveText(["Two weeks late", "One day late", "Tomorrow", "Next month"]);
    await expect(table(page).locator("td.posting")).toHaveText(["Manual Overdue, confirm it", "Automatic Due, not posted yet", "Automatic", "Manual"]);
    await expect(plannedLink(page)).toHaveAccessibleName("Planned 2 past their date");
  });

  test("due later today is not overdue", async ({ page, api }) => {
    const { plan } = await setup(api);
    const noon = new Date();
    noon.setUTCHours(12, 0, 0, 0);
    await plan("Evening", 0, { spent_at: new Date(noon.getTime() + 6 * 3600_000).toISOString() });
    await plan("Morning", 0, { spent_at: new Date(noon.getTime() - 3600_000).toISOString() });
    await page.clock.setFixedTime(noon);
    await page.goto("/transactions?status=planned");
    await expect(table(page).locator("td.posting")).toHaveText(["Manual Overdue, confirm it", "Manual"]);
    await expect(plannedLink(page)).toHaveAccessibleName("Planned 1 past its date");
  });

  test("the saved date filter does not hide planned ones, nor do they change it", async ({ page, api }) => {
    const { plan } = await setup(api);
    await plan("Far away", 200);
    await plan("Soon", 3);
    await page.goto("/transactions");
    await page.locator("#filter-from").fill("2020-01-01");
    await page.locator("#filter-to").fill("2020-01-31");
    await expect(page).toHaveURL(/from=2020-01-01&to=2020-01-31/);
    const saved = await page.evaluate(() => localStorage.getItem("expensetrackr.dateFilter"));

    await plannedLink(page).click();
    await expect(rows(page)).toHaveCount(2);
    await expect(page.locator("#filter-from")).toHaveValue("");
    // A date range works here too, for this view only.
    await page.locator("#filter-from").fill(dateInDays(100));
    await expect(rows(page)).toHaveCount(1);
    await expect(page).toHaveURL(new RegExp(`status=planned&from=${dateInDays(100)}$`));
    expect(await page.evaluate(() => localStorage.getItem("expensetrackr.dateFilter"))).toBe(saved);
    await page.getByRole("button", { name: "Clear filters" }).click();
    await expect(rows(page)).toHaveCount(2);
    await expect(page).toHaveURL(/\/transactions\?status=planned$/);

    await recordedLink(page).click();
    await expect(page.locator("#filter-from")).toHaveValue("2020-01-01");
    await expect(page.locator("#filter-to")).toHaveValue("2020-01-31");
  });

  test("back and forward move between the views; the search and type stay", async ({ page, api }) => {
    const { create, plan } = await setup(api);
    await create({ spent_at: inDays(0), note: "Gym today" });
    await plan("Gym later", 5);
    await plan("Something else", 6);
    await page.goto("/transactions");
    await page.locator("#filter-type").selectOption("expense");
    await page.locator("#filter-q").fill("gym");
    await plannedLink(page).click(); // before the search has run
    await expect(table(page).locator("td.note")).toHaveText(["Gym later"]);
    await expect(page).toHaveURL(/status=planned&type=expense&q=gym$/);
    await expect(page.locator("#filter-type option[value=beginning_balance]")).toBeDisabled();
    await page.goBack();
    await expect(recordedLink(page)).toHaveAttribute("aria-current", "page");
    await expect(row(page, "Gym today")).toBeVisible();
    await expect(row(page, "Gym later")).toHaveCount(0);
    await page.goForward();
    await expect(plannedLink(page)).toHaveAttribute("aria-current", "page");
    await expect(table(page).locator("td.note")).toHaveText(["Gym later"]);
    await page.reload();
    await expect(table(page).locator("td.note")).toHaveText(["Gym later"]);
  });

  test("a slow answer for the view that was left is dropped", async ({ page, api }) => {
    const { create, plan } = await setup(api);
    await create({ spent_at: inDays(0), note: "Recorded one" });
    await plan("Planned one", 5);
    let release = () => {};
    const held = new Promise<void>((resolve) => { release = resolve; });
    let answered = 0;
    await page.route(/\/api\/transactions\?(?!.*to=).*status=planned/, async (route) => {
      await held;
      await route.continue();
      answered++;
    });
    await page.goto("/transactions?status=planned");
    await recordedLink(page).click();
    await expect(row(page, "Recorded one")).toBeVisible();
    const response = page.waitForResponse((r) => r.url().includes("status=planned") && !r.url().includes("to="));
    release();
    await (await response).finished();
    await expect.poll(() => answered).toBe(1);
    await expect(row(page, "Recorded one")).toBeVisible();
    await expect(row(page, "Planned one")).toHaveCount(0);
    await expect(totals(page)).toContainText("Spent −40.00");
  });

  test("every page is loaded before sorting", async ({ page, api }) => {
    const { plan } = await setup(api);
    for (const n of [1, 2, 3, 4, 5]) await plan(`Plan ${n}`, n);
    await page.route("**/api/transactions?*status=planned*", (route) => {
      const url = new URL(route.request().url());
      url.searchParams.set("limit", "2");
      return route.continue({ url: url.href });
    });
    await page.goto("/transactions?status=planned");
    await expect(table(page).locator("td.note")).toHaveText([1, 2, 3, 4, 5].map((n) => `Plan ${n}`));
    await expect(totals(page)).toContainText("Planned spending −200.00");
  });

  test("the recorded list works without the count", async ({ page, api }) => {
    const { create, plan } = await setup(api);
    await create({ spent_at: inDays(0), note: "Lunch" });
    await plan("Late", -2);
    await page.route("**/api/transactions?*status=planned*", (route) => route.fulfill({ status: 500, json: { error: "internal error" } }));
    await page.goto("/transactions");
    await expect(row(page, "Lunch")).toBeVisible();
    await expect(plannedLink(page)).toHaveAccessibleName("Planned");
  });

  test("the dialog suggests the planned day, or today; another day keeps the planned time", async ({ page, api }) => {
    const { plan, balance } = await setup(api);
    const early = await plan("Early", 10);
    await plan("Late", -5, { spent_at: `${dateInDays(-5)}T09:30:00Z` });
    const late = (await api.listTransactions("?status=planned&q=late")).transactions[0];
    await page.goto("/transactions?status=planned");

    await openConfirm(page, "Early");
    await expect(day(page)).toHaveValue(dateInDays(0));
    await expect(day(page)).toBeFocused();
    await day(page).fill(dateInDays(1));
    await submit(page);
    await expect(dialog(page).getByRole("alert")).toHaveText("Choose today or an earlier day.");
    await day(page).fill(dateInDays(0));
    const before = Date.now();
    await submit(page);
    await expect(row(page, "Early")).toHaveCount(0);
    const at = Date.parse((await getTx(page, early.uid)).spent_at);
    expect(Math.abs(at - before)).toBeLessThan(60_000);

    await openConfirm(page, "Late");
    await expect(day(page)).toHaveValue(dateInDays(-5));
    await expect(dialog(page)).toContainText(/Will be recorded as .+ 9:30 AM\./);
    await day(page).fill(dateInDays(-3));
    await page.keyboard.press("Enter");
    await expect(flash(page)).toContainText("Confirmed");
    expect(new Date((await getTx(page, late.uid)).spent_at).toISOString()).toBe(`${dateInDays(-3)}T09:30:00.000Z`);
    expect(await balance()).toBe("20.00");
  });

  test("one confirmed today instead of on its past day gets the current time", async ({ page, api }) => {
    const { plan } = await setup(api);
    const tx = await plan("Late", -5);
    await page.goto("/transactions?status=planned");
    await openConfirm(page, "Late");
    await day(page).fill(dateInDays(0));
    await submit(page);
    await expect(flash(page)).toContainText("Confirmed");
    expect(Math.abs(Date.parse((await getTx(page, tx.uid)).spent_at) - Date.now())).toBeLessThan(120_000);
  });

  test("a refusal is shown in the dialog and it stays planned", async ({ page, api }) => {
    const { plan, balance } = await setup(api);
    const tx = await plan("Rent", -1);
    await page.route("**/confirm", (route) => route.fulfill({ status: 503, json: { error: "exchange rate service unavailable" } }), { times: 1 });
    await page.goto("/transactions?status=planned");
    await openConfirm(page, "Rent");
    await submit(page);
    await expect(dialog(page).getByRole("alert")).toHaveText("Not confirmed, it is still planned: exchange rate service unavailable");
    expect((await getTx(page, tx.uid)).status).toBe("planned");
    expect(await balance()).toBe("100.00");
    await submit(page); // it can be tried again
    await expect(flash(page)).toContainText("Confirmed");
    expect(await balance()).toBe("60.00");
  });

  test("one changed elsewhere is not confirmed; the list shows the latest", async ({ page, api }) => {
    const { plan, balance } = await setup(api);
    const tx = await plan("Old note", -1);
    await page.goto("/transactions?status=planned");
    await openConfirm(page, "Old note");
    await putNote(page, tx, "New note");
    await submit(page);
    await expect(dialog(page)).toBeHidden();
    await expect(flash(page)).toContainText("was changed after this list was loaded");
    await expect(flash(page)).toHaveClass("flash bad");
    await expect(row(page, "New note")).toBeVisible();
    expect(await balance()).toBe("100.00");
    await openConfirm(page, "New note");
    await submit(page);
    await expect(flash(page)).toContainText("Confirmed");
  });

  test("one already posted counts as confirmed", async ({ page, api }) => {
    const { plan, balance } = await setup(api);
    const tx = await plan("Rent", -1);
    await page.goto("/transactions?status=planned");
    await openConfirm(page, "Rent");
    expect((await page.request.post(`/api/transactions/${tx.uid}/confirm`)).status()).toBe(200);
    await submit(page);
    await expect(flash(page)).toContainText("Confirmed 40.00 USD");
    await expect(rows(page)).toHaveCount(0);
    expect(await balance()).toBe("60.00");
  });

  test("from the edit page: unsaved changes first, then back to the list", async ({ page, api }) => {
    const { plan, balance } = await setup(api);
    const tx = await plan("Rent", -1);
    await page.goto("/transactions?status=planned");
    await row(page, "Rent").getByRole("button", { name: /^Actions for/ }).click();
    await page.getByRole("menuitem", { name: "Edit" }).click();
    const confirm = page.locator("#transaction-form").getByRole("button", { name: "Confirm" });
    await expect(confirm).toBeVisible();
    await page.locator("#amount").fill("45");
    await confirm.click();
    await expect(page.locator("#form-status")).toHaveText("Not confirmed: this page has unsaved changes. Save them first, then confirm.");
    await expect(dialog(page)).toBeHidden();
    await expect(page.locator("#amount")).toHaveValue("45");
    await page.locator("#amount").fill("40.00");

    // Changed in another tab: the usual conflict box.
    await putNote(page, tx, "Rent, March");
    await confirm.click();
    await submit(page);
    await expect(page.locator("#conflict")).toContainText("so it was not confirmed");
    await page.getByRole("button", { name: "Reload latest transaction" }).click();
    await expect(page.locator("#note")).toHaveValue("Rent, March");

    await confirm.click();
    await page.keyboard.press("Escape"); // the dialog only, not the page
    await expect(dialog(page)).toBeHidden();
    await expect(confirm).toBeFocused();
    await confirm.click();
    await submit(page);
    await expect(page).toHaveURL(/\/transactions\?status=planned$/);
    await expect(flash(page)).toContainText("Confirmed 40.00 USD");
    expect(await balance()).toBe("60.00");

    await page.goto(`/transactions/${tx.uid}/edit`);
    await expect(page.locator("#note")).toHaveValue("Rent, March");
    await expect(confirm).toBeHidden(); // recorded now
  });

  test("the saved message links to the planned list", async ({ page, api }) => {
    const { plan } = await setup(api);
    const tx = await plan("Rent", 5);
    await page.goto(`/transactions/${tx.uid}/edit`);
    await page.getByRole("button", { name: "Save changes" }).click();
    await flash(page).getByRole("link", { name: "Show planned" }).click();
    await expect(row(page, "Rent")).toBeVisible();
    // Saved from there, the link has nothing to add.
    await row(page, "Rent").getByRole("button", { name: /^Actions for/ }).click();
    await page.getByRole("menuitem", { name: "Edit" }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(flash(page)).toContainText("It is listed under Planned until you confirm it.");
    await expect(flash(page).getByRole("link")).toHaveCount(0);
    await expect(row(page, "Rent")).toHaveClass(/just-saved/);
  });

  test("works from the keyboard", async ({ page, api }) => {
    const { plan, balance } = await setup(api);
    await plan("Rent", -1);
    await page.goto("/transactions?status=planned");
    const trigger = row(page, "Rent").getByRole("button", { name: /^Actions for/ });
    await trigger.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("menuitem")).toHaveText(["Confirm…", "Edit", "Share"]);
    await page.keyboard.press("Enter");
    await expect(day(page)).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(trigger).toBeFocused();
    expect(await balance()).toBe("100.00");
    await page.keyboard.press("Enter");
    await page.keyboard.press("Enter");
    await page.keyboard.press("Enter");
    await expect(flash(page)).toBeFocused();
    expect(await balance()).toBe("60.00");
  });

  test("fits a phone and can be confirmed there @mobile", async ({ page, api, isMobile }) => {
    const { plan, balance } = await setup(api);
    await plan("Overdue rent with a rather long note that needs a second line", -3);
    await plan("Phone bill", 4, { auto_post: true, foreign_amount: "1300.00", foreign_currency: "THB" });
    await page.goto("/transactions");
    await plannedLink(page).click();
    await expect(row(page, "Overdue rent")).toContainText("Overdue, confirm it");
    await expect(rowWith(table(page), "Phone bill").getByText("Automatic")).toBeVisible();
    const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(await overflow()).toBeLessThanOrEqual(0);
    if (isMobile) expect((await plannedLink(page).boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await openConfirm(page, "Overdue rent");
    const box = (await dialog(page).boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize()!.width);
    await submit(page);
    await expect(flash(page)).toBeInViewport();
    await expect(rows(page)).toHaveCount(1);
    expect(await balance()).toBe("60.00");
  });
});
