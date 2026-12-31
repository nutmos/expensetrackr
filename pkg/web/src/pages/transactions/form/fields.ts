// The transaction form's fields, and what the parts of the form share.
import type { Transaction, TransactionType } from "../../../api";
import { currencyScale } from "../../../lib/currencies";
import { sumDecimals } from "../../../lib/decimal";
import { $button, $form, $input, $select } from "../../../lib/dom";

export const form = $form("#transaction-form");
export const typeSelect = $select("#type");
export const amountInput = $input("#amount");
export const currencySelect = $select("#currency");
/** The account the money comes from or goes into (balance_uid). */
export const sourceSelect = $select("#balance_uid");
/** The other balance: a destination, asset or debt (to_balance_uid). */
export const destinationSelect = $select("#to_balance_uid");
export const directionSelect = $select("#adjustment_direction");
export const categorySelect = $select("#category_uid");
export const interestInput = $input("#interest_amount");
export const feeInput = $input("#fee_amount");
export const closeAccountBox = $input("#close_account");
export const gainLossInput = $input("#gain_loss");
export const entireSaleBox = $input("#entire_asset_sale");
export const foreignAmountInput = $input("#foreign_amount");
export const foreignCurrencySelect = $select("#foreign_currency");
export const noteInput = $input("#note");
export const submitBtn = $button("#submit-btn");
export const deleteBtn = $button("#delete-btn");
export const confirmBtn = $button("#confirm-btn");

/** editing: the transaction being edited; null on the add page. */
export const page: { editing: Transaction | null } = { editing: null };

export const currentType = (): TransactionType => (typeSelect.value || "expense") as TransactionType;

/** The exact sum of amounts, with at least the decimals of the form's currency. */
export const sumInCurrency = (amounts: string[]): string => sumDecimals(amounts, currencyScale(currencySelect.value) ?? 0);

/** A typed amount without spaces and thousands separators. */
export const typedAmount = (input: HTMLInputElement): string => input.value.replace(/[,\s]/g, "");
