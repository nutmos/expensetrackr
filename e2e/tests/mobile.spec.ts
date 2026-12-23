// Narrow-screen smoke tests (issue #171). Tagged @mobile: the "mobile"
// project (Pixel 7) runs only these; the desktop project runs them too.
import { test, expect, choose, rowWith } from "./fixtures";

test.describe("phone layout @mobile", () => {
  test("every section is reachable and nothing scrolls sideways", async ({ page, api }) => {
    await api.createBalance({ name: "Pocket money", currency: "USD", balance: "20.00" });

    for (const [tab, heading] of [
      ["Transactions", "Transactions"],
      ["Balances", "Balances"],
      ["Categories", "Categories"],
      ["Reports", "Reports"],
      ["Settings", "Settings"],
    ]) {
      await page.goto("/");
      await page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: tab, exact: true }).click();
      await expect(page.getByRole("heading", { name: heading, exact: true }).first()).toBeVisible();
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(overflow, `${tab} page is wider than the screen`).toBeLessThanOrEqual(0);
    }
  });

  test("the report tabs are one row with the open one in view (issue #328)", async ({ page, api }) => {
    await api.createBalance({ name: "Pocket money", currency: "USD", balance: "20.00" });
    await page.goto("/reports/budgets");
    const tabs = page.locator("#report-tabs");
    await expect(tabs.locator(".active")).toHaveText("Budgets");
    await expect(tabs.locator(".active")).toBeInViewport({ ratio: 1 });
    const tops = await tabs.locator("a").evaluateAll((list) => new Set(list.map((a) => a.getBoundingClientRect().top)).size);
    expect(tops).toBe(1);
  });

  test("tapping the date or time opens the picker", async ({ page, api, hasTouch }) => {
    test.skip(!hasTouch, "touch devices only; a desktop types them (transactions.spec.ts)");
    await api.createBalance({ name: "Pocket money", currency: "USD", balance: "20.00" });
    await page.addInitScript(() => {
      const w = window as unknown as { picked: string[] };
      w.picked = [];
      HTMLInputElement.prototype.showPicker = function () { w.picked.push(this.id); };
    });
    await page.goto("/transactions/new?type=expense");
    await page.locator("#spent_date").tap();
    await page.locator("#spent_time").tap();
    expect(await page.evaluate(() => (window as unknown as { picked: string[] }).picked)).toEqual(["spent_date", "spent_time"]);
  });

  test("report controls are tall enough to tap (issue #332)", async ({ page, api, hasTouch }) => {
    test.skip(!hasTouch, "touch devices only");
    await api.createBalance({ name: "Pocket money", currency: "USD", balance: "20.00" });
    for (const report of ["income-expense", "assets-liabilities", "balance-transactions", "balance-movement", "budgets"]) {
      await page.goto(`/reports/${report}`);
      await expect(page.locator("#report-status")).not.toHaveText("Loading…");
      if (report === "balance-movement") await expect(page.locator("#report-body .line-chart svg")).toBeVisible();
      const controls = page.locator("#view-reports :is(.report-tab, .report-filters :is(button, input, select), summary):visible");
      const heights = await controls.evaluateAll((list) =>
        list.map((e) => ({ what: e.id || e.textContent, height: e.getBoundingClientRect().height })));
      expect(heights.length).toBeGreaterThan(5);
      expect(heights.filter((h) => h.height < 44), report).toEqual([]);
    }

    // In the Balances dropdown the whole row is the target; its checkbox keeps its size.
    await page.goto("/reports/balance-transactions");
    await page.locator("#rb-filter-form .msel-button").tap();
    const option = page.locator("#rb-filter-form .msel-option").first();
    expect((await option.locator("label").boundingBox())!.height).toBeGreaterThanOrEqual(44);
    expect((await option.locator("input").boundingBox())!.height).toBeLessThan(20);
  });

  test("add an expense on a phone", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Pocket money", currency: "USD", balance: "20.00" });
    await api.createCategory({ name: "Snacks" });

    await page.goto("/transactions/new?type=expense");
    await choose(page.locator("#cb-balance_uid-input"), "Pocket", /Pocket money/);
    await page.locator("#amount").fill("3");
    await choose(page.locator("#cb-category_uid-input"), "Snacks", /Snacks/);
    await page.locator("#note").fill("Ice cream");
    await page.getByRole("button", { name: "Save transaction" }).click();

    await expect(rowWith(page.locator("#transaction-table"), "Ice cream")).toBeVisible();
    expect((await api.getBalance(wallet.uid)).balance).toBe("17.00");
  });
});
