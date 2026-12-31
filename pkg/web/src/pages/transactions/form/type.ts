// The type of the form's transaction: which fields it shows, in which order,
// and their texts. The heading names the type (issue #284), so the type menu
// stays hidden until "Change type" opens it.
import { fmtDateTime } from "../../../lib/dates";
import { $, $button } from "../../../lib/dom";
import { isServerRecorded, kindOf } from "../../../lib/labels";
import { balanceByUID } from "../data";
import { directionSign } from "../text";
import { TYPES } from "../types";
import { fillBalances } from "./balance-options";
import { fillCategory, showAmountLabel, stopSplitting } from "./category";
import { currentType, destinationSelect, directionSelect, page, sourceSelect, typeSelect } from "./fields";
import { updatePlanned } from "./planned";
import { showTotalPaid, syncSale } from "./principal";
import { updateReceivedAmount } from "./received-amount";

/**
 * Sets the form up for the selected type, keeping the selected balances (or
 * the given ones) when they fit it.
 */
export function applyType(sourceUID = sourceSelect.value, destinationUID = destinationSelect.value): void {
  const type = currentType();
  const { source, destination, canSplit, hasForeignAmount } = TYPES[type];
  const isRepayment = type === "repay_debt", isSale = type === "asset_sale";

  $("#balance-label").textContent = source.label;
  $("#balance-hint").textContent = source.hint;
  fillBalances(sourceSelect, source.offers, sourceUID);
  if (destination) {
    $("#to-label").textContent = destination.label;
    $("#to-hint").textContent = destination.hint;
  }
  fillBalances(destinationSelect, destination?.offers ?? [], destinationUID);

  const shown = {
    "#to-field": destination, "#foreign-field": hasForeignAmount, "#direction-field": isServerRecorded(type),
    "#charges-field": isRepayment, "#close-field": isRepayment,
    "#sale-field": isSale, "#received-field": isSale, "#entire-field": isSale,
  };
  for (const [selector, isShown] of Object.entries(shown)) $(selector).hidden = !isShown;
  placeFields(isRepayment, isSale);

  if (canSplit) fillCategory(); else stopSplitting();
  showAmountLabel();
  showTotalPaid();
  syncSale();
  showDirectionHint();
  updateReceivedAmount();
  showTitle();
  updatePlanned();
}

function placeFields(isRepayment: boolean, isSale: boolean) {
  // An asset sale starts from the asset: "Asset sold" and the "Entire asset
  // sale" switch come before the principal they fill in. Every other type
  // keeps the destination after the (source) account.
  if (isSale) $("#amount-field").before($("#to-field"), $("#entire-field"));
  else $("#balance-field").after($("#to-field"), $("#entire-field"), $("#close-field"));
  // A repayment's (optional) category belongs to its interest and fees, and a
  // sale's to its gain or loss, so it goes after them; that also keeps the
  // fields above from moving when it appears.
  if (isRepayment) $("#charges-field").after($("#category-field"));
  else if (isSale) $("#sale-field").after($("#category-field"));
  else $("#to-field").before($("#category-field"));
  $("#category-field").after($("#splits-field"));
}

function showTitle() {
  const { newTitle, noun } = TYPES[currentType()], { editing } = page;
  $("#form-title").textContent = editing
    ? `Edit ${noun}: ${isServerRecorded(editing.type) ? directionSign(editing) : ""}${editing.amount} ${editing.currency}, ${fmtDateTime(editing.spent_at)}`
    : newTitle ?? "Add a transaction";
}

/**
 * Balance adjustments: what the direction does to the selected balance (its
 * balance for an asset, its debt for a liability). Beginning balances:
 * whether the balance started at or below zero.
 */
export function showDirectionHint(): void {
  const type = currentType();
  if (!isServerRecorded(type)) return;
  const what = kindOf(balanceByUID(sourceSelect.value)?.type) === "liability" ? "debt" : "balance";
  const isDown = directionSelect.value === "decrease";
  $("#direction-hint").textContent = type === "beginning_balance"
    ? `The ${what} started ${isDown ? "below zero, at minus" : "at"} the amount.`
    : `${isDown ? "Lowers" : "Raises"} the ${what} by the amount.`;
}

// ---- Type menu -------------------------------------------------------------

const changeBtn = $button("#type-change");
export function showTypeMenu(on: boolean): void {
  $("#type-field").hidden = !on;
  changeBtn.hidden = on || typeSelect.disabled;
}

changeBtn.addEventListener("click", () => {
  showTypeMenu(true);
  typeSelect.focus();
});
typeSelect.addEventListener("change", () => applyType());
directionSelect.addEventListener("change", showDirectionHint);
