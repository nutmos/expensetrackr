// How the list, the form and the messages describe a transaction.
import type { Transaction } from "../../api";
import { TRANSACTION_TYPE_LABEL } from "../../lib/labels";
import { categories } from "./data";
import { TYPES } from "./types";

type Described = Pick<Transaction, "amount" | "currency" | "type">;

/** "30.00 USD (Expense)"; amount: the transaction's as formatted by the caller. */
export const amountAndType = ({ currency, type, ...transaction }: Described, amount = transaction.amount): string =>
  `${amount} ${currency} (${TRANSACTION_TYPE_LABEL[type] || type})`;

/** "−" for one that lowered its balance (server-recorded types only). */
export const directionSign = ({ adjustment_direction }: Transaction): "−" | "" => (adjustment_direction === "decrease" ? "−" : "");

/**
 * "from → to"; a return on investment and an asset sale flow from the asset
 * into the receiving account.
 */
export function accountText({ type, account, to_account }: Transaction): string {
  if (type === "return_on_investment" || type === "asset_sale") return `${to_account || "?"} → ${account || "?"}`;
  if (TYPES[type]?.destination) return `${account || "?"} → ${to_account || "?"}`;
  return account || "";
}

/** Transactions carry only the uid of their category. */
export function categoryName(uid: string | null): string {
  if (!uid) return "";
  return categories.find((category) => category.uid === uid)?.name ?? "(unknown category)";
}

/** The category, or a split transaction's (each once, in order), e.g. "Groceries + Household". */
export function categoryText({ splits, category_uid }: Transaction): string {
  if (!splits?.length) return categoryName(category_uid);
  return [...new Set(splits.map((split) => categoryName(split.category_uid)))].join(" + ");
}
