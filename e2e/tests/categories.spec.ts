import { test, expect, rowWith } from "./fixtures";

test.describe("categories", () => {
  test("add, rename and delete a category", async ({ page, account: _ }) => {
    await page.goto("/categories");
    await page.getByRole("link", { name: "+ Add category" }).click();
    await expect(page).toHaveURL(/\/categories\/new$/);

    await page.getByRole("textbox", { name: "Name" }).fill("Groceries");
    await page.locator("#c-type").selectOption("expense");
    await page.getByRole("textbox", { name: /Description/ }).fill("Supermarket");
    await page.getByRole("button", { name: "Save category" }).click();

    await expect(page).toHaveURL(/\/categories$/);
    const row = rowWith(page.locator("#c-groups"), "Groceries");
    await expect(row).toContainText("Supermarket");

    // Rename it; the type cannot change any more.
    await row.getByRole("link", { name: "Edit" }).click();
    await expect(page.locator("#c-type")).toBeDisabled();
    await page.getByRole("textbox", { name: "Name" }).fill("Food shopping");
    await page.getByRole("button", { name: /Save/ }).click();
    await expect(page).toHaveURL(/\/categories$/);
    await expect(rowWith(page.locator("#c-groups"), "Food shopping")).toBeVisible();
    await expect(rowWith(page.locator("#c-groups"), "Groceries")).toHaveCount(0);

    page.once("dialog", (d) => d.accept());
    await rowWith(page.locator("#c-groups"), "Food shopping").getByRole("button", { name: "Delete" }).click();
    await expect(rowWith(page.locator("#c-groups"), "Food shopping")).toHaveCount(0);
  });

  test("set a monthly budget and track it in the budgets report", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "1000.00" });
    const food = await api.createCategory({ name: "Dining", type: "expense" });
    await api.createTransaction({ type: "expense", balance_uid: wallet.uid, category_uid: food.uid, amount: "120.00", currency: "USD", spent_at: new Date().toISOString() });

    await page.goto("/categories");
    await rowWith(page.locator("#c-groups"), "Dining").getByRole("link", { name: "Edit" }).click();
    await page.getByRole("textbox", { name: "Monthly budget" }).fill("100");
    await page.getByRole("button", { name: /Save/ }).click();
    await expect(page).toHaveURL(/\/categories$/);
    await expect(rowWith(page.locator("#c-groups"), "Dining")).toContainText("100.00");

    // Income categories have no budget field.
    await page.goto("/categories/new");
    await page.locator("#c-type").selectOption("income");
    await expect(page.locator("#c-budget-field")).toBeHidden();

    await page.goto("/reports/budgets");
    await expect(page).toHaveURL(/month=\d{4}-\d{2}/);
    const body = page.locator("#report-body");
    await expect(body).toContainText("Dining");
    // Red is kept for an overspent budget (issue #329).
    await expect(body.locator(".bar-fill")).toHaveCSS("background-color", "rgb(220, 38, 38)");
    await expect(body).toContainText("120.00 · 120%");
    await expect(body).toContainText("20.00 over");
  });

  test("the budgets report puts overspent categories first (issue #330)", async ({ page, api }) => {
    const wallet = await api.createBalance({ name: "Wallet", currency: "USD", balance: "1000.00" });
    for (const [name, spent] of [["Art", "50.00"], ["Books", "90.00"], ["Coffee", "150.00"]]) {
      const res = await page.request.post("/api/categories", { data: { name, type: "expense", budget: "100", budget_currency: "USD" } });
      expect(res.status()).toBe(201);
      await api.createTransaction({
        type: "expense", balance_uid: wallet.uid, category_uid: (await res.json()).uid, amount: spent, currency: "USD", spent_at: new Date().toISOString(),
      });
    }

    await page.goto("/reports/budgets");
    const body = page.locator("#report-body");
    await expect(body.locator(".bar-name")).toHaveText(["Coffee", "Books", "Art"]);
    await expect(body.locator(":scope > p").nth(1)).toHaveText("1 category is over budget.");
    await expect(body.locator(".bar-sub").first()).toHaveText("Budget 100.00");
    // The overspent bar runs past the mark; the others end before it.
    const right = async (row: number, cls: string) => {
      const box = await body.locator(".bar-row").nth(row).locator(cls).boundingBox();
      return box!.x + box!.width;
    };
    expect(await right(0, ".bar-fill")).toBeGreaterThan(await right(0, ".bar-limit") + 10);
    expect(await right(1, ".bar-fill")).toBeLessThan(await right(1, ".bar-limit"));
  });

  test("a duplicate name within the type is refused", async ({ page, api }) => {
    await api.createCategory({ name: "Rent", type: "expense" });

    await page.goto("/categories/new");
    await page.getByRole("textbox", { name: "Name" }).fill("Rent");
    await page.getByRole("button", { name: "Save category" }).click();
    await expect(page).toHaveURL(/\/categories\/new$/);
    await expect(page.locator("#category-form")).toContainText(/already|exists|duplicate/i);
  });
});
