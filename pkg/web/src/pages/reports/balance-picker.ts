// The "Balances" choice of a report (searchable, Select all): ?balance=<uid>[,<uid>…].
import type { Balance, BalanceList } from "../../api";
import { $select, el, option } from "../../lib/dom";
import { BALANCE_TYPES } from "../../lib/labels";
import { getJSON } from "../../lib/request";
import { addMultiselect, syncMultiselect } from "../../widgets/multiselect";
import { reportBody, showStatus, smallNote } from "./page";
import { submitOnChange } from "./range-form";

function balanceOption(balance: Balance) {
  const element = option(balance.uid, `${balance.name} (${balance.currency})${balance.hidden ? " · hidden" : ""}`);
  element.dataset.short = balance.name; // for the multiselect's summary
  return element;
}

/** Offers balances under the headings of their types; emptyText when there are none. */
export function offerBalances(select: HTMLSelectElement, balances: Balance[], emptyText: string): void {
  select.replaceChildren();
  if (!balances.length) select.append(option("", emptyText));
  for (const { id, label } of BALANCE_TYPES) {
    const members = balances.filter((balance) => balance.type === id);
    if (!members.length) continue;
    const group = el("optgroup");
    group.label = label;
    group.append(...members.map(balanceOption));
    select.append(group);
  }
}

export const chosenUIDs = (select: HTMLSelectElement): string[] => [...select.selectedOptions].map((chosen) => chosen.value).filter(Boolean);

/** The balances a link asks for. */
export const uidsInURL = (query: URLSearchParams): Set<string> =>
  new Set((query.get("balance") || "").split(",").map((uid) => uid.trim()).filter(Boolean));

/**
 * A link may name balances that are hidden (or deleted) since: says above the
 * report that they were left out, instead of silently showing others.
 */
export function showDropped(count: number, one: string, many: string, advice: string): void {
  if (!count || !reportBody.childElementCount) return;
  const text = count === 1
    ? `${one} in the link is hidden or no longer exists, so it is not shown.`
    : `${count} ${many} in the link are hidden or no longer exist, so they are not shown.`;
  reportBody.prepend(smallNote(`${text} ${advice}`.trim()));
}

export function balancePicker(selector: string) {
  const select = $select(selector);
  let balances: Balance[] = []; // the ones offered
  let droppedCount = 0; // how many asked-for ones are not

  addMultiselect(select, "balances");
  submitOnChange(select);

  async function loadOptions() {
    balances = [];
    try {
      const { res, body } = await getJSON<BalanceList>("/api/balances"); // hidden balances are not offered
      if (res.ok) balances = (body.balances || []).filter((balance) => !balance.hidden);
    } catch (_) { /* empty list */ }
    offerBalances(select, balances, "No balances yet");
  }

  const uids = () => chosenUIDs(select);

  return {
    uids,
    /** The query that keeps the choice in the URL. */
    query: (): Record<string, string> => (uids().length ? { balance: uids().join(",") } : {}),
    nameOf: (uid: string) => balances.find((balance) => balance.uid === uid)?.name ?? uid,
    /** A balance's place among all of them; 0 if it is not offered. */
    placeOf: (uid: string) => Math.max(0, balances.findIndex((balance) => balance.uid === uid)),

    /** Offers the balances and selects the URL's; none (left) = the first one. */
    async setFromURL(query: URLSearchParams) {
      const wanted = uidsInURL(query);
      await loadOptions();
      if (!balances.length) return;
      for (const offered of select.options) offered.selected = wanted.has(offered.value);
      droppedCount = wanted.size - select.selectedOptions.length;
      if (!select.selectedOptions.length) select.options[0].selected = true;
      syncMultiselect(select);
    },

    showNothingChosen: () => showStatus(balances.length ? "Choose at least one balance." : "Add a balance first."),

    /** Says once that balances of the link were left out. */
    noteDropped() {
      const count = droppedCount;
      droppedCount = 0;
      const them = count === 1 ? "it" : "them";
      showDropped(count, "A balance", "balances", `Unhide ${them} under Balances to report on ${them}.`);
    },
  };
}
