// Display names of the API's transaction and balance types.
import type { BalanceKind, BalanceType, TransactionType } from "../api";

export const TRANSACTION_TYPE_LABEL: Record<TransactionType, string> = {
  expense: "Expense", income: "Income", transfer: "Transfer", asset_purchase: "Asset Purchase",
  return_on_investment: "Return on Investment", asset_sale: "Asset Sale", repay_debt: "Repay Debt",
  balance_adjustment: "Balance Adjustment", beginning_balance: "Beginning Balance",
};

/** The same in sentence case, as reports show it: "Asset purchase". */
export function transactionTypeText(type: TransactionType): string {
  const label = TRANSACTION_TYPE_LABEL[type] || type;
  return label[0] + label.slice(1).toLowerCase();
}

export const BALANCE_TYPE_LABEL: Record<BalanceType, string> = {
  payment_account: "Payment account", credit_card: "Credit card",
  other_asset: "Other asset", other_liability: "Other liability",
};

/** The balance types in the order they are listed, with their group headings. */
export const BALANCE_TYPES: { id: BalanceType; label: string; kind: BalanceKind }[] = [
  { id: "payment_account", label: "Payment accounts", kind: "asset" },
  { id: "credit_card", label: "Credit cards", kind: "liability" },
  { id: "other_asset", label: "Other assets", kind: "asset" },
  { id: "other_liability", label: "Other liabilities", kind: "liability" },
];

export const kindOf = (type: string | undefined): BalanceKind | undefined => BALANCE_TYPES.find((entry) => entry.id === type)?.kind;

/** Types recorded by the server: with each balance, and by editing its amount. */
export const isServerRecorded = (type: TransactionType): boolean => type === "balance_adjustment" || type === "beginning_balance";
