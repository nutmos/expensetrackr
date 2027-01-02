// The "Balances" choice of a report (searchable, Select all): ?balance=<uid>[,<uid>…].
import type { Balance, BalanceList } from "../../api";
import { $select, el, option } from "../../lib/dom";
import { BALANCE_TYPES } from "../../lib/labels";
import { getJSON } from "../../lib/request";
import { addMultiselect, closeMultiselect, syncMultiselect } from "../../widgets/multiselect";
import { reportBody, showStatus, smallNote, visits } from "./page";
import { submitOnChange } from "./range-form";
import type { rangeForm } from "./range-form";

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
  if (!count) return;
  const text = count === 1
    ? `${one} in the link is hidden or no longer exists, so it is not shown.`
    : `${count} ${many} in the link are hidden or no longer exist, so they are not shown.`;
  reportBody.prepend(smallNote(`${text} ${advice}`.trim()));
}

export function balancePicker(selector: string) {
  const select = $select(selector);
  let balances: Balance[] = []; // the ones offered

  addMultiselect(select, "balances");
  submitOnChange(select);

  function offer(offered: Balance[], emptyText: string) {
    balances = offered;
    offerBalances(select, balances, emptyText);
    syncMultiselect(select);
  }

  const uids = () => chosenUIDs(select);

  return {
    uids,
    /** The query that keeps the choice in the URL. */
    query: (): Record<string, string> => (uids().length ? { balance: uids().join(",") } : {}),
    /** Whether any balance is offered: not while they load, or when that failed. */
    isReady: () => balances.length > 0,
    nameOf: (uid: string) => balances.find((balance) => balance.uid === uid)?.name ?? uid,
    /** A balance's place among all of them; 0 if it is not offered. */
    placeOf: (uid: string) => Math.max(0, balances.findIndex((balance) => balance.uid === uid)),

    /**
     * Offers the balances, selects the URL's (none left = the first one) and
     * shows the report of the form, which has the URL's range already.
     */
    async enter(query: URLSearchParams, form: Pick<ReturnType<typeof rangeForm>, "saveQuery" | "applyIfValid">) {
      // The form still has the choice of the last visit: remove it at once,
      // even if the new list takes a while or never arrives.
      const isCurrent = visits.begin();
      offer([], "Loading balances…");
      closeMultiselect(select);
      showStatus("Loading balances…");
      const visible = await visibleBalances();
      if (!isCurrent()) return;
      if (!visible) {
        offer([], "Balances unavailable");
        showStatus("Could not load balances. Reload the page to try again.");
        return; // the URL keeps the link's balances, for the reload
      }

      offer(visible, "No visible balances");
      const wanted = uidsInURL(query);
      for (const offered of select.options) offered.selected = wanted.has(offered.value);
      const droppedCount = wanted.size - uids().length;
      if (visible.length && !uids().length) select.options[0].selected = true;
      syncMultiselect(select);
      form.saveQuery();

      const them = droppedCount === 1 ? "it" : "them";
      const noteDropped = () => showDropped(droppedCount, "A balance", "balances", `Unhide ${them} under Balances to report on ${them}.`);
      if (!visible.length) {
        showStatus("No visible balances. Add a balance or unhide one under Balances.");
        noteDropped();
        return;
      }
      const applied = form.applyIfValid();
      const isShown = visits.join();
      await applied;
      // Also when the report failed to load: the URL no longer names them.
      if (isShown()) noteDropped();
    },

    showNothingChosen: () => showStatus("Choose at least one balance."),
  };
}

/** The balances that are not hidden; null if they could not be loaded. */
async function visibleBalances(): Promise<Balance[] | null> {
  try {
    const { res, body } = await getJSON<BalanceList>("/api/balances");
    return res.ok && body.balances ? body.balances.filter((balance) => !balance.hidden) : null;
  } catch (_) {
    return null;
  }
}
