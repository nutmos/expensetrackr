// Narrow-screen smoke tests (issue #171). Tagged @mobile: the "mobile"
// project (Pixel 7) runs only these; the desktop project runs them too.
import { test, expect, choose, rowWith } from "./fixtures";

test.describe("phone layout @mobile", () => {
  test("every section is reachable and nothing scrolls sideways", async ({ page, api, isMobile }) => {
    await api.createBalance({ name: "Pocket money", currency: "USD", balance: "20.00" });

    for (const [tab, heading] of [
      ["Transactions", "Transactions"],
      ["Balances", "Balances"],
      ["Categories", "Categories"],
      ["Reports", "Reports"],
      ["Settings", "Settings"],
    ]) {
      await page.goto("/");
      const sections = page.getByRole("navigation", { name: "Sections" });
      if (isMobile && tab === "Categories") { // on the Settings page there (issue #278)
        await sections.getByRole("link", { name: "Settings", exact: true }).click();
        await page.getByRole("navigation", { name: "More" }).getByRole("link", { name: tab, exact: true }).click();
      } else {
        await sections.getByRole("link", { name: tab, exact: true }).click();
      }
      await expect(page.getByRole("heading", { name: heading, exact: true }).first()).toBeVisible();
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(overflow, `${tab} page is wider than the screen`).toBeLessThanOrEqual(0);
    }
  });

  test("the sections and Add stay in thumb reach, clear of the list (issue #278)", async ({ page, api, isMobile }) => {
    test.skip(!isMobile, "narrow screens only");
    const wallet = await api.createBalance({ name: "Pocket money", currency: "USD", balance: "90.00" });
    const snacks = await api.createCategory({ name: "Snacks" });
    for (let i = 0; i < 15; i++) {
      await api.createTransaction({
        type: "expense", balance_uid: wallet.uid, category_uid: snacks.uid, amount: "1.00", currency: "USD",
        spent_at: new Date().toISOString(), note: `Snack ${i}`,
      });
    }
    await page.goto("/transactions");
    const rows = page.locator("#transaction-table tbody tr:not(.day-head)");
    await expect(rows).toHaveCount(16); // and the beginning balance
    const nav = page.getByRole("navigation", { name: "Sections" });
    const add = page.getByRole("link", { name: "+ Add transaction" });

    // One row of four, at the bottom edge, wherever the page is scrolled to.
    const tabs = nav.getByRole("link");
    await expect(tabs).toHaveText(["Transactions", "Balances", "Reports", "Settings"]);
    const tops = await tabs.evaluateAll((list) => new Set(list.map((a) => a.getBoundingClientRect().top)).size);
    expect(tops).toBe(1);
    for (const y of [0, 1e6]) {
      await page.evaluate((top) => window.scrollTo(0, top), y);
      await expect(add).toBeInViewport({ ratio: 1 });
      const box = (await nav.boundingBox())!;
      expect(Math.round(box.y + box.height)).toBe(await page.evaluate(() => window.innerHeight));
    }

    // Scrolled to the end, neither covers the last thing on the page.
    const totals = (await page.locator("#totals").boundingBox())!;
    expect(totals.y + totals.height).toBeLessThanOrEqual((await add.boundingBox())!.y);

    await add.click();
    await expect(page).toHaveURL(/\/transactions\/new$/);
  });

  test("Categories sit under Settings (issue #278)", async ({ page, account: _account, isMobile }) => {
    test.skip(!isMobile, "narrow screens only");
    await page.goto("/categories");
    const nav = page.getByRole("navigation", { name: "Sections" });
    const settings = nav.getByRole("link", { name: "Settings", exact: true });
    await expect(settings).toHaveAttribute("aria-current", "true");
    const color = (name: string) => nav.getByRole("link", { name, exact: true }).evaluate((a) => getComputedStyle(a).color);
    expect(await color("Settings")).not.toBe(await color("Balances"));
    // Turned to a wide screen and back, only one tab is ever the current one.
    const phone = page.viewportSize()!;
    const current = page.locator("#app-nav [aria-current]");
    await page.setViewportSize({ width: 900, height: 420 });
    await expect(current).toHaveText(["Categories"]);
    await page.setViewportSize(phone);
    await expect(settings).toHaveAttribute("aria-current", "true");

    await page.getByRole("link", { name: "← Settings" }).click();
    await expect(page).toHaveURL(/\/settings$/);
    await expect(settings).toHaveAttribute("aria-current", "page");
  });

  test("an expense takes three lines, other types name themselves (issue #278)", async ({ page, api, isMobile }) => {
    test.skip(!isMobile, "narrow screens only");
    const wallet = await api.createBalance({ name: "Pocket money", currency: "USD", balance: "90.00" });
    const snacks = await api.createCategory({ name: "Snacks" });
    const pay = await api.createCategory({ name: "Pay", type: "income" });
    const base = { balance_uid: wallet.uid, amount: "4.00", currency: "USD", spent_at: new Date().toISOString() };
    await api.createTransaction({ ...base, type: "expense", category_uid: snacks.uid, note: "Plain" });
    await api.createTransaction({ ...base, type: "expense", category_uid: snacks.uid, note: "Abroad", foreign_amount: "130.00", foreign_currency: "THB" });
    await api.createTransaction({ ...base, type: "income", category_uid: pay.uid, note: "Wages", foreign_amount: "130.00", foreign_currency: "THB" });
    await page.goto("/transactions");
    const row = (note: string) => rowWith(page.locator("#transaction-table"), note);

    // "Expense" is there for screen readers only; "Income" is written out.
    const expense = (await row("Plain").getByRole("cell", { name: "Expense", exact: true }).boundingBox())!;
    expect(expense.width).toBeLessThanOrEqual(1);
    expect(expense.height).toBeLessThanOrEqual(1);
    expect((await row("Wages").getByRole("cell", { name: "Income", exact: true }).boundingBox())!.width).toBeGreaterThan(30);

    // Account, category, note: each right under the last, also when a foreign
    // amount makes the right-hand side taller.
    for (const note of ["Plain", "Abroad"]) {
      const boxes = await Promise.all(["acct", "cat", "note"].map((c) => row(note).locator(`td.${c}`).boundingBox()));
      expect(boxes[1]!.y - (boxes[0]!.y + boxes[0]!.height), note).toBeLessThan(8);
      expect(boxes[2]!.y - (boxes[1]!.y + boxes[1]!.height), note).toBeLessThan(8);
      expect(boxes[2]!.y - boxes[0]!.y, note).toBeLessThan(60);
    }
    // The income row has the type on a line of its own between them.
    const wages = await Promise.all(["acct", "type", "cat", "note"].map((c) => row("Wages").locator(`td.${c}`).boundingBox()));
    for (let i = 1; i < wages.length; i++) {
      const gap = wages[i]!.y - (wages[i - 1]!.y + wages[i - 1]!.height);
      expect(gap).toBeGreaterThanOrEqual(-1);
      expect(gap).toBeLessThan(8);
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

  test("a just-saved row is highlighted without gaps", async ({ page, api, isMobile }) => {
    test.skip(!isMobile, "narrow screens only");
    const wallet = await api.createBalance({ name: "Pocket money", currency: "USD", balance: "20.00" });
    const snacks = await api.createCategory({ name: "Snacks" });
    for (const note of ["Ice cream", "Crisps"]) {
      await api.createTransaction({
        type: "expense", balance_uid: wallet.uid, category_uid: snacks.uid, amount: "3.00", currency: "USD",
        spent_at: new Date().toISOString(), note,
      });
    }
    // The row's own background also fills the gaps between its cells.
    const none = "rgba(0, 0, 0, 0)";

    await page.goto("/transactions");
    const row = (note: string) => rowWith(page.locator("#transaction-table"), note);
    await row("Ice cream").getByRole("button").click();
    await page.getByRole("menuitem", { name: "Edit" }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(row("Ice cream")).toHaveClass(/just-saved/);
    await expect(row("Ice cream")).not.toHaveCSS("background-color", none);
    await expect(row("Crisps")).toHaveCSS("background-color", none);

    await page.goto("/balances");
    const balance = rowWith(page.locator(".balance-table"), "Pocket money");
    await expect(balance).toHaveCSS("background-color", none);
    await balance.getByRole("button").click();
    await page.getByRole("menuitem", { name: "Edit" }).click();
    await page.getByRole("button", { name: "Save changes" }).click();
    await expect(balance).toHaveClass(/just-saved/);
    await expect(balance).not.toHaveCSS("background-color", none);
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
