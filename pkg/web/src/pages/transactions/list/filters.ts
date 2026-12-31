// The filters of the transactions list. They live in the URL
// (?from=YYYY-MM-DD&to=YYYY-MM-DD&type=…&q=…, and status=planned for the
// planned transactions) so they survive add/edit round trips, reloads and the
// back button.
import type { TransactionType } from "../../../api";
import { listRange, rememberRange } from "../../../lib/date-range";
import { setDateRange } from "../../../lib/dates";
import { $, $button, $form, $input, $link, $select } from "../../../lib/dom";
import { isServerRecorded } from "../../../lib/labels";
import { markCurrent, replaceQuery } from "../../../lib/router";

export const LIST = "/transactions";
export const PLANNED_LIST = LIST + "?status=planned";

const fromInput = $input("#filter-from");
const toInput = $input("#filter-to");
const typeSelect = $select("#filter-type");
const searchInput = $input("#filter-q");

let planned = false;
/** Whether the list shows planned transactions (?status=planned). */
export const showsPlanned = (): boolean => planned;
export const searchText = (): string => searchInput.value.trim();
export const chosenType = (): TransactionType | "" => typeSelect.value as TransactionType | "";
export const hasRange = (): boolean => !!(fromInput.value || toInput.value);

const isRecordType = (type: string) => isServerRecorded(type as TransactionType);

/** The query of a list page: only what is set. */
function pageQuery(values: Record<string, string>) {
  return new URLSearchParams(Object.entries(values).filter(([, value]) => value));
}

/** The filters as the API takes them: whole days in this device's time zone. */
export function apiQuery(): URLSearchParams {
  const params = pageQuery({ type: typeSelect.value, q: searchText(), status: planned ? "planned" : "" });
  setDateRange(params, fromInput.value, toInput.value);
  return params;
}

// ---- From the URL ----------------------------------------------------------

/** Switches between the recorded and the planned transactions. */
export function setPlanned(on: boolean): void {
  planned = on;
  markCurrent($("#tx-recorded"), !on);
  markCurrent($("#tx-planned"), on);
  $("#tx-posting-head").hidden = !on;
  // Types recorded by the server can't be planned.
  for (const option of typeSelect.options) {
    if (isRecordType(option.value)) option.hidden = option.disabled = on;
  }
}

/**
 * Without a range in the URL the list shows the range last applied on any
 * transaction list (within 24 hours), else the current month (issue #183).
 * Planned transactions are usually after that range, so their view shows all
 * dates unless its URL has a range, and does not change the remembered one.
 */
export function setFromURL(query: URLSearchParams): void {
  const range = planned && !query.has("from") && !query.has("to") ? { from: "", to: "" } : listRange(query);
  fromInput.value = range.from;
  toInput.value = range.to;
  const type = query.get("type") || "";
  typeSelect.value = [...typeSelect.options].some((option) => option.value === type && !option.disabled) ? type : "";
  searchInput.value = query.get("q") || "";
  updateViewLinks();
}

// The other view keeps the search and the type; the dates belong to each view.
function updateViewLinks() {
  const type = typeSelect.value, q = searchText();
  const href = (query: URLSearchParams) => LIST + (query.size ? `?${query}` : "");
  $link("#tx-recorded").href = href(pageQuery({ type, q }));
  $link("#tx-planned").href = href(pageQuery({ status: "planned", type: isRecordType(type) ? "" : type, q }));
}

// ---- By the user -----------------------------------------------------------
// Filters apply as soon as they change; there is no Filter button (issue
// #283). Search waits for a pause in typing; Enter applies it at once.

let searchTimer: number | undefined;
export function cancelPendingSearch(): void { clearTimeout(searchTimer); }

/** Calls onApply when the user has changed the filters; the URL has them by then. */
export function onFilterChange(onApply: () => void): void {
  const apply = () => {
    cancelPendingSearch();
    const from = fromInput.value, to = toInput.value;
    if (!planned) rememberRange(from, to);
    replaceQuery(pageQuery({ status: planned ? "planned" : "", from, to, type: typeSelect.value, q: searchText() }));
    updateViewLinks();
    onApply();
  };
  $form("#filter-form").addEventListener("submit", (ev) => { ev.preventDefault(); apply(); });
  searchInput.addEventListener("input", () => {
    updateViewLinks();
    cancelPendingSearch();
    searchTimer = setTimeout(apply, 300);
  });
  searchInput.addEventListener("keydown", (ev) => {
    if (ev.key !== "Enter") return;
    ev.preventDefault();
    apply();
  });
  for (const field of [fromInput, toInput, typeSelect]) field.addEventListener("change", apply);
  const clearOnClick = (selector: string, fields: { value: string }[]) => $button(selector).addEventListener("click", () => {
    for (const field of fields) field.value = "";
    apply();
  });
  clearOnClick("#filter-clear", [fromInput, toInput, typeSelect, searchInput]);
  clearOnClick("#show-all-dates", [fromInput, toInput]); // under an empty list
}
