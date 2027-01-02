// Shared fixtures for the specs.
//
// - `account`: every test gets its own freshly registered account (created
//   with the first-run owner's session), and `page` is already logged in as
//   it. Tests therefore never see each other's data and can run in parallel.
// - `api`: helpers that seed data through the JSON API as that account, for
//   the preconditions of a test; what the test is about goes through the page.
// - Every test fails if the page throws or reports a Content Security Policy
//   violation (the web page must keep to the strict CSP, docs/auth.md).
import { randomBytes } from "node:crypto";
import { test as base, expect, type APIRequestContext, type Locator, type Page } from "@playwright/test";
import { ownerStatePath } from "../env";

export type Account = { username: string; password: string; displayName: string };

export type Balance = { uid: string; name: string; type: string; currency: string; balance?: string; debt?: string };
export type Category = { uid: string; name: string; type: string };
export type Transaction = { uid: string; amount: string; currency: string; type: string; note?: string };

export const PASSWORD = "e2e-password-123";

export function uniqueName(prefix: string): string {
  return `${prefix}-${randomBytes(3).toString("hex")}`;
}

// A username that fits the rules (3–32 chars: lowercase letters, digits, . _ -).
function newUsername(): string {
  return "e2e-" + randomBytes(6).toString("hex");
}

// Registers an account with the first-run owner's session (registration is
// closed to anonymous callers after first run).
export async function registerAccount(
  playwright: { request: { newContext(o: object): Promise<APIRequestContext> } },
  baseURL: string,
  displayName = "E2E User",
): Promise<Account> {
  const owner = await playwright.request.newContext({ baseURL, storageState: ownerStatePath });
  try {
    const account = { username: newUsername(), password: PASSWORD, displayName };
    const res = await owner.post("/api/auth/register", {
      data: { username: account.username, password: account.password, display_name: displayName },
    });
    expect(res.status(), await res.text()).toBe(201);
    return account;
  } finally {
    await owner.dispose();
  }
}

async function json<T>(res: Awaited<ReturnType<APIRequestContext["get"]>>, status: number): Promise<T> {
  expect(res.status(), `${res.url()}: ${await res.text()}`).toBe(status);
  return (await res.json()) as T;
}

// Seeding helpers; they share the page's cookies (page.request).
export class Api {
  constructor(private readonly request: APIRequestContext) {}

  createBalance(input: { name?: string; type?: string; currency?: string; balance?: string; debt?: string; limit?: string }): Promise<Balance> {
    const body: Record<string, string> = { name: uniqueName("Account"), type: "payment_account", currency: "USD", ...input };
    // Asset types need a starting balance, liability types a debt.
    const liability = body.type === "credit_card" || body.type === "other_liability";
    if (liability) {
      body.debt ??= "0";
      body.limit ??= "0";
    }
    else body.balance ??= "0";
    return this.request.post("/api/balances", { data: body }).then((r) => json<Balance>(r, 201));
  }

  getBalance(uid: string): Promise<Balance> {
    return this.request.get(`/api/balances/${uid}`).then((r) => json<Balance>(r, 200));
  }

  createCategory(input: { name?: string; type?: "expense" | "income"; budget?: string; budget_currency?: string }): Promise<Category> {
    const body = { name: uniqueName("Category"), type: "expense", ...input };
    return this.request.post("/api/categories", { data: body }).then((r) => json<Category>(r, 201));
  }

  createTransaction(input: Record<string, unknown>): Promise<Transaction> {
    return this.request.post("/api/transactions", { data: input }).then((r) => json<Transaction>(r, 201));
  }

  listTransactions(query = ""): Promise<{ transactions: Transaction[]; count: number }> {
    return this.request.get(`/api/transactions${query}`).then((r) => json(r, 200));
  }
}

type Fixtures = {
  account: Account;
  api: Api;
  pageErrors: string[];
};

export const test = base.extend<Fixtures>({
  pageErrors: [
    async ({ page }, use) => {
      const errors: string[] = [];
      page.on("pageerror", (err) => errors.push(`page error: ${err.message}`));
      page.on("console", (msg) => {
        if (msg.type() === "error" && /Content Security Policy/i.test(msg.text())) errors.push(`CSP: ${msg.text()}`);
      });
      await use(errors);
      expect(errors, "the page threw or broke the CSP").toEqual([]);
    },
    { auto: true },
  ],

  account: async ({ playwright, page, baseURL }, use) => {
    const account = await registerAccount(playwright, baseURL!);
    const res = await page.request.post("/api/auth/login", {
      data: { username: account.username, password: account.password },
    });
    expect(res.status(), await res.text()).toBe(200);
    await use(account);
  },

  api: async ({ page, account: _account }, use) => {
    await use(new Api(page.request));
  },
});

export { expect };

// Picks an option of a searchable dropdown (widgets/combobox.ts): type to filter,
// click the option whose label matches, and check the choice stuck and the
// list closed (it must not reopen when the click falls on the field's label).
export async function choose(combo: Locator, search: string, option: string | RegExp): Promise<void> {
  await combo.click();
  await combo.fill(search);
  await combo.page().getByRole("option", { name: option }).first().click();
  await expect(combo).toHaveValue(option);
  await expect(combo).toHaveAttribute("aria-expanded", "false");
}

// The combobox that stands in for the <select> inside the <label> with this
// text (e.g. "Currency", "Payment account").
export function comboIn(page: Page | Locator, label: string | RegExp): Locator {
  return page.locator("label").filter({ hasText: label }).getByRole("combobox");
}

// A row of the transactions or balances list, by text it contains.
export function rowWith(scope: Page | Locator, text: string | RegExp): Locator {
  return scope.locator("tbody tr").filter({ hasText: text });
}
