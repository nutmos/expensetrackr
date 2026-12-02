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

  test("a duplicate name within the type is refused", async ({ page, api }) => {
    await api.createCategory({ name: "Rent", type: "expense" });

    await page.goto("/categories/new");
    await page.getByRole("textbox", { name: "Name" }).fill("Rent");
    await page.getByRole("button", { name: "Save category" }).click();
    await expect(page).toHaveURL(/\/categories\/new$/);
    await expect(page.locator("#category-form")).toContainText(/already|exists|duplicate/i);
  });
});
