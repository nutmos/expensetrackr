// What goes with the principal of an asset sale (its gain or loss) and of a
// debt repayment (interest and fees). Both are optional.
import { isNegative, isPlainDecimal, isZero, negate, withoutSign } from "../../../lib/decimal";
import { $, $input } from "../../../lib/dom";
import { fmtAmount } from "../../../lib/format";
import { balanceByUID } from "../data";
import { fillCategory } from "./category";
import { amountInput, closeAccountBox, currencySelect, currentType, destinationSelect, entireSaleBox, feeInput, gainLossInput, interestInput, sumInCurrency, typedAmount } from "./fields";

// ---- Debt repayment --------------------------------------------------------

/** "Total paid" under the interest and fees. */
export function showTotalPaid(): void {
  const totalEl = $("#charges-total");
  totalEl.textContent = "";
  if (currentType() !== "repay_debt" || (isZero(interestInput.value) && isZero(feeInput.value))) return;
  const amounts = [amountInput, interestInput, feeInput].map((input) => input.value.trim()).filter(Boolean);
  if (!amounts.every(isPlainDecimal)) return;
  totalEl.textContent = `Total paid: ${fmtAmount(sumInCurrency(amounts))} ${currencySelect.value.toUpperCase()}`.trimEnd() + ".";
}

/**
 * Closing repayment: switching it on (or picking another card or loan while
 * it is on) fills in the principal with the remaining debt; the user can
 * still change it afterwards.
 */
export function principalFromDebt(): void {
  if (currentType() !== "repay_debt" || !closeAccountBox.checked) return;
  const debt = balanceByUID(destinationSelect.value)?.debt?.trim() ?? "";
  if (!isPlainDecimal(debt) || isZero(debt)) return;
  amountInput.value = debt;
  showTotalPaid();
}

// ---- Asset sale ------------------------------------------------------------
// Total received and gain / loss fill each other in (issue #204): received =
// principal + gain or loss. Changing the principal (or the currency) keeps the
// one the user typed in last and recomputes the other.

const receivedInput = $input("#sale_received");
let typedLast: "gain" | "received" = "gain";

export function resetSale(): void {
  typedLast = "gain";
  receivedInput.value = "";
}

/**
 * Entire asset sale: like principalFromDebt, with what is left to sell. A
 * balance of 0 (the principal was already recovered) fills in 0: everything
 * received is then a gain (issue #257).
 */
export function principalFromAsset(): void {
  if (currentType() !== "asset_sale" || !entireSaleBox.checked) return;
  const left = balanceByUID(destinationSelect.value)?.balance?.trim() ?? "";
  if (!isPlainDecimal(left)) return;
  amountInput.value = left;
  syncSale();
}

export function syncSale(): void {
  $("#sale-received-err").textContent = "";
  if (currentType() !== "asset_sale") return;
  if (typedLast === "received") gainFromReceived();
  else receivedFromGain();
}

function gainFromReceived() {
  const principal = amountInput.value.trim(), received = typedAmount(receivedInput);
  if (received && !isPlainDecimal(received)) {
    $("#sale-received-err").textContent = "Enter a positive amount, e.g. 1050.00.";
    return;
  }
  if (received && !isPlainDecimal(principal)) return;
  const gainLoss = received && sumInCurrency([received, negate(principal)]);
  const text = isZero(gainLoss) ? "" : gainLoss;
  if (gainLossInput.value === text) return;
  gainLossInput.value = text;
  fillCategory(); // of a gain or of a loss
}

function receivedFromGain() {
  receivedInput.value = "";
  const principal = amountInput.value.trim(), gainLoss = gainLossInput.value.trim();
  if (!isPlainDecimal(principal) || (gainLoss && !isPlainDecimal(withoutSign(gainLoss)))) return;
  const received = sumInCurrency([principal, gainLoss].filter(Boolean));
  if (!isNegative(received)) receivedInput.value = received; // the server explains: a loss can't exceed the principal
}

// ---- Init ------------------------------------------------------------------

for (const input of [interestInput, feeInput]) {
  input.addEventListener("input", () => { fillCategory(); showTotalPaid(); });
}
gainLossInput.addEventListener("input", () => { typedLast = "gain"; fillCategory(); syncSale(); });
receivedInput.addEventListener("input", () => { typedLast = "received"; syncSale(); });
entireSaleBox.addEventListener("change", principalFromAsset);
closeAccountBox.addEventListener("change", principalFromDebt);
