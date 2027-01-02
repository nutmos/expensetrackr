// The choices of the form's balance fields.
import type { Balance, BalanceType } from "../../../api";
import { currencyScale } from "../../../lib/currencies";
import { isNegative, isZero } from "../../../lib/decimal";
import { el, hasOption, option } from "../../../lib/dom";
import { BALANCE_TYPES, kindOf } from "../../../lib/labels";
import { balances } from "../data";

// Issues #28, #188: assets show their balance, liabilities their debt as a
// positive amount; negatives (an overdrawn account, a card in credit) in
// brackets.
function amountText({ type, currency, balance, debt }: Balance) {
  const amount = String((kindOf(type) === "liability" ? debt : balance) ?? "").trim() || "0";
  const size = amount.replace(/^[-+]/, ""), scale = currencyScale(currency);
  const decimals = scale === undefined ? {} : { minimumFractionDigits: scale, maximumFractionDigits: scale };
  let text = size;
  try { text = new Intl.NumberFormat(undefined, { style: "currency", currency, ...decimals }).format(size as `${number}`); } catch (_) { /* not a currency code */ }
  return isNegative(amount) && !isZero(amount) ? `(${text})` : text;
}

// "Wallet · $50.00": name and current amount (no uid, code or type). The type
// is the group's heading; typing it (e.g. "card") still lists that group
// because the combobox matches against it.
const balanceOption = (balance: Balance) =>
  option(balance.uid, `${balance.name} · ${amountText(balance)}${balance.hidden ? " (hidden)" : ""}`);

/**
 * Offers the balances of these types, grouped as on the Balances page, and
 * selects keep if it is one of them. Hidden balances are offered only when
 * already selected (editing an older transaction on one).
 */
export function fillBalances(select: HTMLSelectElement, types: BalanceType[], keep: string): void {
  select.replaceChildren(option("", "Select a balance…"));
  for (const { id, label } of BALANCE_TYPES.filter((type) => types.includes(type.id))) {
    const members = balances.filter((balance) => balance.type === id && (!balance.hidden || balance.uid === keep));
    if (!members.length) continue;
    const group = el("optgroup");
    group.label = label;
    group.append(...members.map(balanceOption));
    select.append(group);
  }
  if (keep && hasOption(select, keep)) select.value = keep;
}
