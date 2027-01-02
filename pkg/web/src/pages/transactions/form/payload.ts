// The request body for the form as it is now. PUT is a full replace, so what
// is left out of an edit becomes none or false.
import type { AdjustmentDirection } from "../../../api";
import { isServerRecorded } from "../../../lib/labels";
import { TYPES } from "../types";
import type { TransactionPayload } from "../types";
import { isSplit, needsCategory, splitPayload } from "./category";
import {
  amountInput, categorySelect, closeAccountBox, currencySelect, currentType, destinationSelect, directionSelect, entireSaleBox,
  feeInput, foreignAmountInput, foreignCurrencySelect, gainLossInput, interestInput, noteInput, sourceSelect,
} from "./fields";
import { autoPostRadio, plannedBox } from "./planned";
import { typedReceivedAmount } from "./received-amount";
import { spentAtValue } from "./spent-at";

export function formPayload(): TransactionPayload {
  const type = currentType();
  const { destination, canSplit, hasForeignAmount } = TYPES[type];
  // Sent as shown, even if the time has passed since: a planned transaction
  // may be dated in the past.
  const planned = plannedBox.checked;
  const payload: TransactionPayload = {
    type,
    currency: currencySelect.value.toUpperCase(),
    balance_uid: sourceSelect.value,
    spent_at: spentAtValue(),
    status: planned ? "planned" : "posted",
    auto_post: planned && autoPostRadio.checked,
    note: noteInput.value.trim(),
  };
  if (destination) payload.to_balance_uid = destinationSelect.value;
  if (isServerRecorded(type)) payload.adjustment_direction = directionSelect.value as AdjustmentDirection;
  if (canSplit && isSplit()) payload.splits = splitPayload(); // the server adds them up into the amount
  else {
    payload.amount = amountInput.value.trim();
    if (needsCategory()) payload.category_uid = categorySelect.value || undefined;
  }
  if (type === "repay_debt") {
    payload.interest_amount = interestInput.value.trim() || undefined;
    payload.fee_amount = feeInput.value.trim() || undefined;
    payload.close_account = closeAccountBox.checked || undefined;
  }
  if (type === "asset_sale") {
    payload.gain_loss = gainLossInput.value.trim() || undefined;
    payload.entire_asset_sale = entireSaleBox.checked || undefined;
  }
  // Otherwise the server converts with the market rate (and keeps a saved
  // conversion on edit if nothing it depends on changed). An empty one is
  // sent too, so the server can say that it is missing.
  payload.to_amount = typedReceivedAmount() ?? undefined;
  // Sent when either half is filled so the server can report the missing one.
  if (hasForeignAmount) {
    payload.foreign_amount = foreignAmountInput.value.trim() || undefined;
    payload.foreign_currency = foreignCurrencySelect.value.toUpperCase() || undefined;
  }
  return payload; // JSON leaves out what is undefined
}
