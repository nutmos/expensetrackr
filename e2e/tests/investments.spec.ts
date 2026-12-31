import type { Page } from "@playwright/test";
import { test, expect, type Api, type Balance } from "./fixtures";

const REPORT = "/reports/investment-summary";
const body = (page: Page) => page.locator("#report-body");
const status = (page: Page) => page.locator("#report-status");
const picker = (page: Page) => page.locator("#ri-filter-form .msel");
const hiddenBox = (page: Page) => page.getByRole("checkbox", { name: "Include sold and hidden assets" });
// An asset's row in the table of figures, and a figure in it by its column.
const row = (page: Page, name: string) =>
  page.locator(".investment-table tbody tr").filter({ has: page.getByRole("link", { name, exact: true }) });
const figure = (page: Page, name: string, column: string) => row(page, name).locator(`td[data-label="${column}"]`);
const bar = (page: Page, name: string) => body(page).getByRole("listitem").filter({ hasText: name });

async function expectFigures(page: Page, name: string, figures: Record<string, string>) {
  for (const [column, text] of Object.entries(figures)) await expect(figure(page, name, column), `${name}: ${column}`).toHaveText(text);
}

const createAsset = (api: Api, name: string, balance: string, currency = "USD") =>
  api.createBalance({ name, type: "other_asset", currency, balance });

// Edits the balance by hand, which records a balance adjustment.
async function editBalance(page: Page, asset: Balance, amount: string) {
  const { version } = await (await page.request.get(`/api/balances/${asset.uid}`)).json();
  const res = await page.request.put(`/api/balances/${asset.uid}`, {
    data: { name: asset.name, type: asset.type, currency: asset.currency, balance: amount, version },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
}

async function hide(page: Page, asset: Balance) {
  expect((await page.request.post(`/api/balances/${asset.uid}/hide`)).ok()).toBeTruthy();
}

const spentAt = () => new Date().toISOString();

// Dividends of the asset, received in wallet.
async function payReturn(api: Api, asset: Balance, wallet: Balance, amount: string) {
  const dividends = await api.createCategory({ type: "income" });
  await api.createTransaction({
    type: "return_on_investment", balance_uid: wallet.uid, to_balance_uid: asset.uid, category_uid: dividends.uid,
    amount, currency: wallet.currency, spent_at: spentAt(),
  });
}

async function sell(api: Api, asset: Balance, wallet: Balance, principal: string, gain: string, entire = false) {
  const category = await api.createCategory({ type: gain.startsWith("-") ? "expense" : "income" });
  await api.createTransaction({
    type: "asset_sale", balance_uid: wallet.uid, to_balance_uid: asset.uid, category_uid: category.uid,
    amount: principal, gain_loss: gain, entire_asset_sale: entire, currency: asset.currency, spent_at: spentAt(),
  });
}

async function pickOnly(page: Page, name: string) {
  await picker(page).locator(".msel-button").click();
  await picker(page).getByRole("button", { name: "Clear" }).click();
  await picker(page).locator(".msel-option", { hasText: name }).getByRole("checkbox").check();
  await page.keyboard.press("Escape");
}

test.describe("investments report (issue #497)", () => {
  test("a gain and a loss, with where they came from", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "5000.00" });
    const fund = await createAsset(api, "Global fund", "1000.00");
    const shares = await createAsset(api, "Tech shares", "400.00");
    const buying = await api.createCategory({ name: "Investing" });
    await api.createTransaction({
      type: "asset_purchase", balance_uid: wallet.uid, to_balance_uid: fund.uid, category_uid: buying.uid,
      amount: "200.00", currency: "USD", spent_at: spentAt(),
    });
    await payReturn(api, fund, wallet, "30.00");
    await sell(api, fund, wallet, "400.00", "60.00");
    await editBalance(page, fund, "950.00"); // 800.00 before
    await editBalance(page, shares, "300.00");

    await page.goto("/reports");
    await expect(page.locator("#report-tabs a").last()).toHaveText("Investments");
    await page.getByRole("link", { name: "Investments" }).click();
    await expect(page).toHaveURL(new RegExp(`${REPORT}$`));

    // The answer comes first: 240.00 made and 100.00 lost on 1,600.00.
    const lead = body(page).locator(".report-lead");
    await expect(lead).toHaveCount(1);
    await expect(lead).toContainText("+140.00 USD +8.75%");
    await expect(lead.locator("strong")).toHaveClass("pos-text");
    const summary = body(page).locator(".report-summary");
    await expect(summary.nth(0)).toContainText(/Money put in\s*1,600\.00/);
    await expect(summary.nth(0)).toContainText(/Current value\s*1,250\.00/);
    await expect(summary.nth(0)).toContainText(/Money taken out\s*460\.00/);
    await expect(summary.nth(1)).toContainText(/Income\s*\+30\.00/);
    await expect(summary.nth(1)).toContainText(/Sale results\s*\+60\.00/);
    await expect(summary.nth(1)).toContainText(/Value changes\s*\+50\.00/);

    // A loss has its sign and a pattern, not only another colour.
    await expect(body(page).getByRole("listitem")).toHaveCount(2);
    await expect(body(page).getByRole("listitem").first()).toContainText("Global fund");
    await expect(bar(page, "Global fund")).toContainText("+240.00");
    await expect(bar(page, "Global fund").locator(".bar-neg")).toHaveCount(0);
    await expect(bar(page, "Tech shares")).toContainText("−100.00");
    await expect(bar(page, "Tech shares").locator(".bar-neg")).toHaveCount(1);

    await expectFigures(page, "Global fund", {
      "Money put in": "1,200.00", "Current value": "950.00", "Money taken out": "460.00", "Income": "+30.00",
      "Sale results": "+60.00", "Value changes": "+150.00", "Total return": "+240.00", "Return %": "+20.00%",
    });
    await expectFigures(page, "Tech shares", {
      "Money put in": "400.00", "Current value": "300.00", "Money taken out": "0.00", "Income": "0.00",
      "Sale results": "0.00", "Value changes": "−100.00", "Total return": "−100.00", "Return %": "−25.00%",
    });
    await expect(body(page).getByText("left out")).toHaveCount(0);

    await row(page, "Global fund").getByRole("link").click();
    await expect(page).toHaveURL(new RegExp(`/balances/${fund.uid}$`));
  });

  test("sold and hidden assets are left out unless asked for", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "0.00" });
    await createAsset(api, "Fund", "100.00");
    const gold = await createAsset(api, "Gold", "500.00");
    const car = await createAsset(api, "Old car", "50.00");
    await editBalance(page, gold, "600.00");
    await sell(api, gold, wallet, "500.00", "100.00", true); // hides it, with 100.00 left on it
    await hide(page, car);

    await page.goto(REPORT);
    await expect(body(page)).toContainText("2 sold or hidden assets are left out.");
    await expect(row(page, "Fund")).toBeVisible();
    await expect(row(page, "Gold")).toHaveCount(0);

    await hiddenBox(page).check();
    await expect(page).toHaveURL(new RegExp(`${REPORT}\\?hidden=1$`));
    await expect(picker(page).locator(".msel-summary")).toHaveText("All assets (3)");
    await expect(row(page, "Gold").locator(".badge")).toHaveText("sold");
    await expect(row(page, "Old car").locator(".badge")).toHaveText("hidden");
    await expect(row(page, "Fund").locator(".badge")).toHaveCount(0);
    await expect(body(page).getByText("left out")).toHaveCount(0);
    // The gain counts once, though the balance was edited up before the sale.
    await expectFigures(page, "Gold", {
      "Money put in": "500.00", "Current value": "0.00", "Money taken out": "600.00",
      "Sale results": "+100.00", "Value changes": "0.00", "Total return": "+100.00", "Return %": "+20.00%",
    });

    await page.reload();
    await expect(hiddenBox(page)).toBeChecked();
    await expect(row(page, "Gold")).toBeVisible();

    await hiddenBox(page).uncheck();
    await expect(page).toHaveURL(new RegExp(`${REPORT}$`));
    await expect(body(page)).toContainText("2 sold or hidden assets are left out.");
    await expect(row(page, "Fund")).toBeVisible();
    await expect(row(page, "Gold")).toHaveCount(0);
  });

  test("the picked assets are kept in the URL", async ({ page, api }) => {
    await api.createBalance({ name: "Wallet", currency: "USD", balance: "10.00" });
    const fund = await createAsset(api, "Fund", "100.00");
    const gold = await createAsset(api, "Gold", "200.00");
    const boat = await createAsset(api, "Boat", "300.00");
    await hide(page, boat);

    await page.goto(REPORT);
    await expect(picker(page).locator(".msel-summary")).toHaveText("All assets (2)");
    await expect(row(page, "Fund")).toBeVisible();
    await picker(page).locator(".msel-button").click();
    await expect(picker(page).locator(".msel-option")).toHaveText(["Fund (USD)", "Gold (USD)"]); // no accounts, none hidden
    await page.keyboard.press("Escape");

    await pickOnly(page, "Gold");
    await expect(page).toHaveURL(new RegExp(`\\?balance=${gold.uid}$`));
    await expect(row(page, "Gold")).toBeVisible();
    await expect(row(page, "Fund")).toHaveCount(0);
    await expect(body(page).locator(".report-summary").first()).toContainText("200.00");
    // Also counted when the assets are named.
    await expect(body(page)).toContainText("1 sold or hidden asset is left out.");

    await page.reload();
    await expect(picker(page).locator(".msel-summary")).toHaveText("Gold");
    await expect(row(page, "Gold")).toBeVisible();
    await expect(row(page, "Fund")).toHaveCount(0);

    // Hidden ones join the choice.
    await hiddenBox(page).check();
    await expect(row(page, "Boat")).toBeVisible();
    await expect(row(page, "Fund")).toHaveCount(0);
    await expect.poll(() => new URL(page.url()).searchParams.get("balance")?.split(",").sort()).toEqual([boat.uid, gold.uid].sort());
    await expect(page).toHaveURL(/hidden=1/);

    // A link to a hidden asset, without the checkbox, says it is not shown.
    await page.goto(`${REPORT}?balance=${boat.uid},${fund.uid}`);
    await expect(row(page, "Fund")).toBeVisible();
    await expect(row(page, "Boat")).toHaveCount(0);
    await expect(body(page)).toContainText("An asset in the link is hidden or no longer exists");
    await page.goto(`${REPORT}?balance=${boat.uid}&hidden=1`);
    await expect(row(page, "Boat")).toBeVisible();
    await expect(row(page, "Fund")).toHaveCount(0);
  });

  test("nothing to report on says what to do", async ({ page, api }) => {
    await api.createBalance({ name: "Wallet", currency: "USD", balance: "10.00" });
    await page.goto(REPORT);
    await expect(status(page)).toContainText("No assets yet.");
    await expect(status(page)).toContainText("Other asset");
    await expect(body(page).getByRole("link", { name: "Add a balance" })).toHaveAttribute("href", "/balances/new");

    const boat = await createAsset(api, "Boat", "300.00");
    await hide(page, boat);
    await page.reload();
    await expect(status(page)).toContainText("Your only asset is sold or hidden.");
    await hiddenBox(page).check();
    await expect(row(page, "Boat")).toBeVisible();

    await picker(page).locator(".msel-button").click();
    await picker(page).getByRole("button", { name: "Clear" }).click();
    await page.keyboard.press("Escape");
    await expect(status(page)).toHaveText("Choose at least one asset.");
    await expect(body(page)).toBeEmpty();
    await page.reload();
    await expect(status(page)).toHaveText("Choose at least one asset.");
  });

  test("an asset that started at 0 has no percentage, and why", async ({ page, api }) => {
    const gold = await createAsset(api, "Gold", "0.00");
    await editBalance(page, gold, "900.00");
    await page.goto(REPORT);
    await expect(body(page).locator(".report-lead")).toContainText("+900.00 USD no percentage");
    await expect(figure(page, "Gold", "Return %")).toHaveText("None");
    const note = page.locator(".investment-note");
    await expect(note).toContainText("started at 0");
    await expect(note).toContainText("edit its beginning balance");
    await expect(note.getByRole("link", { name: "its transactions" })).toHaveAttribute("href", `/balances/${gold.uid}`);
  });

  test("without exchange rates each currency is shown on its own", async ({ page, api }) => {
    // The tests' server has no exchange rates.
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "10.00" });
    const fund = await createAsset(api, "Euro fund", "100.00", "EUR");
    const gold = await createAsset(api, "Gold", "200.00");
    await editBalance(page, gold, "250.00");
    await payReturn(api, fund, wallet, "7.00");

    await page.goto(REPORT);
    const sections = body(page).locator(".report-currency");
    await expect(sections).toHaveCount(4); // why not combined, EUR, USD, the table
    await expect(sections.nth(0)).toContainText("Can't combine currencies");
    await expect(sections.nth(1)).toContainText("Unavailable");
    await expect(sections.nth(1).getByRole("listitem")).toContainText("—");
    await expect(sections.nth(2).locator(".report-lead")).toContainText("+50.00 USD +25.00%");
    // A return paid in dollars can't be added to euros; the rest is known.
    await expectFigures(page, "Euro fund", {
      "Money put in": "100.00", "Income": "Unavailable7.00 USD", "Value changes": "0.00", "Total return": "Unavailable", "Return %": "Unavailable",
    });
    await expect(page.locator(".investment-note")).toContainText("Income and total return are unavailable:");
  });

  test("several currencies are added up in the base currency", async ({ page, api }) => {
    const fund = await createAsset(api, "Euro fund", "100.00", "EUR");
    const gold = await createAsset(api, "Gold", "200.00");
    await editBalance(page, fund, "90.00");
    await editBalance(page, gold, "250.00");
    // The tests' server has no exchange rates, so the reply is filled in.
    await page.route("**/api/reports/investment-summary?*", async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      const figures = (invested: string, value: string, change: string, percent: string) => ({
        invested, value, taken_out: "0.00", income: "0.00", sale_result: "0.00", value_change: change, total_return: change, return_percent: percent,
      });
      const converted: Record<string, object> = {
        [fund.uid]: figures("120.00", "108.00", "-12.00", "-10.00"), [gold.uid]: figures("200.00", "250.00", "50.00", "25.00"),
      };
      for (const a of json.assets) a.converted = converted[a.balance.uid];
      json.combined = { currency: "USD", count: 2, ...figures("320.00", "358.00", "38.00", "11.88") };
      json.conversion = { currency: "USD", method: "latest", error: null, rates: [{ from: "EUR", to: "USD", rate: "1.2", date: "2026-12-30", source: "frankfurter" }] };
      await route.fulfill({ response, json });
    });
    await page.goto(REPORT);
    const all = body(page).locator(".report-combined");
    await expect(all.locator(".report-lead")).toContainText("+38.00 USD +11.88%");
    await expect(all.getByRole("listitem")).toHaveText([/Gold.*\+50\.00.*\+25\.00%/, /Euro fund.*−12\.00.*−10\.00% · −10\.00 EUR/]);
    await expect(all).toContainText("1 EUR = 1.2 USD");
    const eur = body(page).locator("details").filter({ hasText: "EUR" });
    await expect(eur.locator("summary")).toContainText("Total return −10.00 (−10.00%)");
    await expect(eur.locator(".report-lead")).toBeHidden();
    await eur.locator("summary").click();
    await expect(eur.locator(".report-lead")).toContainText("−10.00 EUR −10.00%");
    await expect(figure(page, "Euro fund", "Money put in")).toHaveText("100.00");
  });

  test("on a phone each asset is a block and nothing scrolls sideways @mobile", async ({ page, api, isMobile }) => {
    test.skip(!isMobile, "phone layout");
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "0.00" });
    const fund = await createAsset(api, "A fund with a rather long name that has to wrap or be cut", "12345678.90");
    const gold = await createAsset(api, "Gold", "0.00");
    await payReturn(api, fund, wallet, "1234567.89");
    await editBalance(page, fund, "22345678.90");
    await editBalance(page, gold, "100.00");
    await page.goto(REPORT);
    await expect(row(page, fund.name)).toBeVisible();
    await expect(page.locator(".investment-table thead")).toBeHidden();
    await expect(figure(page, "Gold", "Total return")).toHaveCSS("display", "flex");
    const wide = () => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(await wide()).toBe(0);
    expect(await body(page).locator(".table-wrap").evaluate((e) => e.scrollWidth - e.clientWidth)).toBe(0);
    await expect(page.locator("#report-tabs .active")).toBeInViewport({ ratio: 1 });

    for (const control of [picker(page).locator(".msel-button"), page.locator("#ri-filter-form .inline-check")]) {
      expect((await control.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    }
    await picker(page).locator(".msel-button").tap();
    await expect(picker(page).locator(".msel-panel")).toBeInViewport({ ratio: 1 });
    expect(await wide()).toBe(0);
  });
});
