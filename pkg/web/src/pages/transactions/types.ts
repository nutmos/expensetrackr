// What differs between the transaction types on the form, and the requests'
// bodies.
import type { AdjustmentDirection, BalanceType, CategoryType, Transaction, TransactionType } from "../../api";

/** One part of a split in a request body. */
export interface SplitPayload {
  amount: string;
  category_uid: string;
  note?: string;
}

/** Body of POST /api/transactions and PUT /api/transactions/:uid. */
export interface TransactionPayload {
  type: TransactionType;
  amount?: string;
  currency: string;
  balance_uid: string;
  spent_at: string;
  status: Transaction["status"];
  auto_post: boolean;
  note: string;
  to_balance_uid?: string;
  to_amount?: string;
  category_uid?: string;
  splits?: SplitPayload[];
  adjustment_direction?: AdjustmentDirection;
  interest_amount?: string;
  fee_amount?: string;
  close_account?: boolean;
  gain_loss?: string;
  entire_asset_sale?: boolean;
  foreign_amount?: string;
  foreign_currency?: string;
}

/** One of the form's balance fields: the balances it offers, and its texts. */
interface BalanceField {
  offers: BalanceType[];
  label: string;
  hint: string;
}

interface TypeSettings {
  /** The form's heading for a new one; missing for types only the server records. */
  newTitle?: string;
  /** Names it in the edit page's heading. */
  noun: string;
  /** balance_uid. */
  source: BalanceField;
  /** to_balance_uid, for the types that have one. */
  destination?: BalanceField;
  /** The kind of category it must have. Repayments and sales may have one, see form/category.ts. */
  category?: CategoryType;
  /** Can be split into parts, each with its own category (issue #237). */
  canSplit?: boolean;
  /** May record a foreign-currency amount (reference only; never moves a balance). */
  hasForeignAmount?: boolean;
  /** What saving does to the balances, shown above Save (issue #279). */
  effect: string;
}

const ACCOUNTS: BalanceType[] = ["payment_account", "credit_card"];
const ANY_BALANCE: BalanceType[] = ["payment_account", "credit_card", "other_asset", "other_liability"];
const ACCOUNTS_HINT = "Payment accounts and credit cards.";
const ADJUSTMENT_EFFECT = "Editing it moves its balance by the difference.";

export const TYPES: Record<TransactionType, TypeSettings> = {
  expense: {
    newTitle: "Add an expense", noun: "expense",
    source: { offers: ACCOUNTS, label: "Payment account", hint: ACCOUNTS_HINT },
    category: "expense", canSplit: true, hasForeignAmount: true,
    effect: "Lowers the account’s balance, or raises the card’s debt.",
  },
  income: {
    newTitle: "Add income", noun: "income",
    source: { offers: ACCOUNTS, label: "Received into", hint: "Payment accounts and credit cards (e.g. cash rebates)." },
    category: "income", canSplit: true, hasForeignAmount: true,
    effect: "Raises the account’s balance, or lowers the card’s debt.",
  },
  transfer: {
    newTitle: "Add a transfer", noun: "transfer",
    source: { offers: ANY_BALANCE, label: "From (source)", hint: "Any balance." },
    destination: { offers: ANY_BALANCE, label: "To (destination)", hint: "Any balance (e.g. pay a credit card, save to an asset, repay a loan)." },
    effect: "Moves the amount from the source to the destination.",
  },
  asset_purchase: {
    newTitle: "Add an asset purchase", noun: "asset purchase",
    source: { offers: ACCOUNTS, label: "Paid from", hint: ACCOUNTS_HINT },
    destination: { offers: ["other_asset"], label: "To (destination)", hint: "Other assets only (the asset you bought)." },
    category: "expense", hasForeignAmount: true,
    effect: "Pays like an expense and raises the asset’s value by the same amount.",
  },
  return_on_investment: {
    newTitle: "Add a return on investment", noun: "return on investment",
    source: { offers: ACCOUNTS, label: "Received into", hint: ACCOUNTS_HINT },
    // Link only: the investment the return came from; its value does not change.
    destination: { offers: ["other_asset"], label: "Investment", hint: "Other assets only (the investment this return is tied to)." },
    category: "income", hasForeignAmount: true,
    effect: "Raises the account’s balance; the asset’s value is unchanged.",
  },
  asset_sale: {
    newTitle: "Sell an asset", noun: "asset sale",
    source: { offers: ACCOUNTS, label: "Received into", hint: "Payment accounts and credit cards (where the sale proceeds arrive)." },
    destination: { offers: ["other_asset"], label: "Asset sold", hint: "Other assets only (its value goes down by the principal)." },
    effect: "Lowers the asset’s value by the principal; the account receives the principal plus the gain (or minus the loss).",
  },
  repay_debt: {
    newTitle: "Repay a debt", noun: "debt repayment",
    source: { offers: ["payment_account"], label: "Paid from", hint: "Payment accounts." },
    destination: { offers: ["credit_card", "other_liability"], label: "Debt repaid", hint: "Credit cards and other liabilities (its debt goes down)." },
    effect: "Lowers the account’s balance by the principal plus any interest and fees, and the debt by the principal.",
  },
  // Recorded by manual balance edits, so only when editing one.
  balance_adjustment: {
    noun: "balance adjustment",
    source: { offers: ANY_BALANCE, label: "Adjusted balance", hint: "Any balance." },
    effect: ADJUSTMENT_EFFECT,
  },
  // Recorded with each balance, so only when editing one; its balance is fixed.
  beginning_balance: {
    noun: "beginning balance",
    source: { offers: ANY_BALANCE, label: "Balance", hint: "The balance it starts; it cannot change." },
    effect: ADJUSTMENT_EFFECT,
  },
};

/** Whether a new transaction can have this type (?type= in /transactions/new). */
export const canAdd = (type: string): type is TransactionType => Object.hasOwn(TYPES, type) && !!TYPES[type as TransactionType].newTitle;
