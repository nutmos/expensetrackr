// The balances and categories that the transaction pages offer and name.
import type { Balance, BalanceList, Category, CategoryList } from "../../api";
import { loadCurrencies } from "../../lib/currencies";
import { getJSON } from "../../lib/request";

export let balances: Balance[] = [];
export let categories: Category[] = [];

export const balanceByUID = (uid: string): Balance | undefined => balances.find((balance) => balance.uid === uid);

// Both keep the previous list when loading fails.

/**
 * Loads the balances (hidden ones too: an edited transaction may use one) and
 * the currencies' decimals. Called every time the form opens, so amounts
 * reflect the latest saves.
 */
export async function loadBalances(): Promise<void> {
  await loadCurrencies();
  try {
    const { res, body } = await getJSON<BalanceList>("/api/balances?include_hidden=true");
    if (res.ok) balances = body.balances || [];
  } catch (_) { /* keep previous list */ }
}

export async function loadCategories(): Promise<void> {
  try {
    const { res, body } = await getJSON<CategoryList>("/api/categories");
    if (res.ok) categories = body.categories || [];
  } catch (_) { /* keep previous list */ }
}
