// Step 1 of adding a transaction: /transactions/new without a type shows the
// types to choose from; the form then opens with ?type=<type>.
import type { Balance, TransactionType } from "../../../api";
import { $, isPlainClick } from "../../../lib/dom";
import { isUUID, navigate } from "../../../lib/router";
import { balanceByUID, loadBalances } from "../data";
import { TYPES } from "../types";
import { form } from "./fields";

const picker = $("#tx-type-picker");
const choices = [...picker.querySelectorAll<HTMLAnchorElement>(".type-choice")];

/** Shows the type picker or the form (exactly one). */
export function showPicker(on: boolean): void {
  picker.hidden = !on;
  $(".form-head").hidden = on;
  if (on) $("#type-hint").hidden = true;
  form.hidden = on;
}

/**
 * ?balance=<uid> on /transactions/new (issue #235: "+ Add transaction" on a
 * balance's page): the balance to preselect, if it is a valid uid.
 */
export function presetBalanceUID(query: URLSearchParams): string {
  const uid = (query.get("balance") || "").toLowerCase();
  return isUUID(uid) ? uid : "";
}

/** The field where a balance fits for a type, if any. The source wins when both do (a transfer). */
export function fieldFor(type: TransactionType, balance: Balance): "source" | "destination" | undefined {
  const { source, destination } = TYPES[type];
  if (source.offers.includes(balance.type)) return "source";
  return destination?.offers.includes(balance.type) ? "destination" : undefined;
}

/**
 * Shows the picker. It carries ?balance= on to the form, and with a balance
 * shows only the types that can use it (every type if the balance is
 * unknown: the form then just won't preselect it).
 */
export async function pickType(balanceUID: string, isCurrent: () => boolean): Promise<void> {
  showPicker(true);
  for (const choice of choices) {
    const target = new URL(choice.href);
    if (balanceUID) target.searchParams.set("balance", balanceUID); else target.searchParams.delete("balance");
    choice.setAttribute("href", target.pathname + target.search);
    choice.hidden = false;
  }
  if (balanceUID) {
    await loadBalances();
    if (!isCurrent()) return;
    const balance = balanceByUID(balanceUID);
    for (const choice of choices) {
      const type = new URL(choice.href).searchParams.get("type") as TransactionType;
      choice.hidden = !!balance && !fieldFor(type, balance);
    }
  }
  choices.find((choice) => !choice.hidden)?.focus();
}

// Picking a type replaces the picker in history, so Back (and Cancel / Save,
// which return to the list) skip it.
picker.addEventListener("click", (ev) => {
  const choice = isPlainClick(ev) && (ev.target as Element).closest<HTMLAnchorElement>("a.type-choice");
  if (!choice) return;
  ev.preventDefault();
  const target = new URL(choice.href);
  navigate(target.pathname + target.search, { replace: true });
});
