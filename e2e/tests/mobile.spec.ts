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
