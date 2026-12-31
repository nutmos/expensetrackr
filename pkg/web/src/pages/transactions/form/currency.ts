// Currency (issue #284): normally the selected account's, shown as text under
// the amount (and beside it); "Change currency" opens the menu. The menu also
// opens when the currency differs from the account's.
import { currencyText, setCurrency } from "../../../lib/currencies";
import { $, $button, el, withAttributes } from "../../../lib/dom";
import { focusCombobox } from "../../../widgets/combobox";
import { balanceByUID } from "../data";
import { amountInput, currencySelect, sourceSelect } from "./fields";

const changeBtn = $button("#currency-change");
let isOpen = false;

export function closeCurrencyMenu(): void { isOpen = false; }
export function openCurrencyMenu(): void {
  isOpen = true;
  showCurrency();
}

export function showCurrency(): void {
  const code = currencySelect.value;
  const account = balanceByUID(sourceSelect.value);
  if (account && code && code !== account.currency) isOpen = true;
  $("#currency-field").hidden = !isOpen;
  changeBtn.hidden = isOpen;
  $("#currency-unit").textContent = code ? currencyText(code) : "—";
  $("#currency-source").textContent = isOpen ? ""
    : !code ? "The currency comes from the account you choose."
    : account ? `In ${account.currency}, the currency of ${account.name}.` : `In ${code}.`;
}

/**
 * A transaction's currency must match its (source) balance: picking a balance
 * fills in its currency (still selectable; the server reports a mismatch
 * under the currency field).
 */
export function currencyFromAccount(): void {
  const account = balanceByUID(sourceSelect.value);
  if (account) setCurrency(currencySelect, account.currency);
  showCurrency();
}

// ---- The account and currency of the last expense --------------------------

const STORAGE_KEY = "expense-log:last";

export function rememberDefaults(currency: string, balanceUID: string): void {
  try { localStorage.setItem(STORAGE_KEY, JSON.stringify({ currency, balance_uid: balanceUID })); } catch (_) { /* storage unavailable */ }
}

export function restoreDefaults(): void {
  try {
    const saved = JSON.parse(localStorage.getItem(STORAGE_KEY) || "{}");
    if (saved.currency) setCurrency(currencySelect, saved.currency);
    if (saved.balance_uid) sourceSelect.value = saved.balance_uid;
  } catch (_) { /* none */ }
  currencyFromAccount();
}

changeBtn.addEventListener("click", () => {
  openCurrencyMenu();
  focusCombobox(currencySelect);
});
// The currency code sits beside the amount, between it and the calculator
// button (widgets/calculator.ts builds that row on DOMContentLoaded, before
// this runs).
document.addEventListener("DOMContentLoaded", () => {
  amountInput.after(withAttributes(el("span", "unit"), { id: "currency-unit", "aria-hidden": "true" }));
  amountInput.parentElement?.classList.add("with-unit");
});
