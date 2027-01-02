// Transactions: list page (/transactions). It shows recorded transactions, or
// planned ones with ?status=planned: those are all loaded, soonest first, so
// the ones past their date are on top.
import type { ApiError, Transaction, TransactionList } from "../../../api";
import { loadCurrencies } from "../../../lib/currencies";
import { $, $button } from "../../../lib/dom";
import { hideFlash, showFlash, takeFlash } from "../../../lib/flash";
import { countOf } from "../../../lib/format";
import { TRANSACTION_TYPE_LABEL } from "../../../lib/labels";
import { errText, getJSON, requestTracker } from "../../../lib/request";
import { route } from "../../../lib/router";
import { confirmedText, openConfirm } from "../confirm-dialog";
import { loadCategories } from "../data";
import { visits } from "../visits";
import { addRows, clearRows } from "./day-groups";
import { LIST, apiQuery, cancelPendingSearch, chosenType, hasRange, onFilterChange, searchText, setFromURL, setPlanned, showsPlanned } from "./filters";
import { renderTotals } from "./totals";

const FLASH = "transactions";
// The list loads this many rows at a time; "Load more" fetches the next page
// with the API's next_cursor (issue #86).
const PAGE_SIZE = 100;

const statusEl = $("#list-status");
const loadMoreBtn = $button("#tx-load-more");
const allDatesBtn = $button("#show-all-dates");

let loaded: Transaction[] = []; // the rows shown, in order
let nextCursor: string | null = null; // of the next page, or null on the last one
let isAccountEmpty = false; // no recorded transactions at all, whatever the filters

async function enter(query: URLSearchParams) {
  cancelPendingSearch();
  const planned = query.get("status") === "planned";
  // The rows of the other view go at once, so they are never shown under the wrong name.
  if (planned !== showsPlanned()) {
    clearRows();
    loaded = [];
    nextCursor = null;
    renderTotals(loaded, planned);
  }
  setPlanned(planned);
  setFromURL(query);
  const highlightUID = takeFlash(FLASH);
  if (planned) $("#flash-transactions").querySelector("a")?.remove(); // "Show planned"
  loadPastCount();
  await loadList(highlightUID);
}

// ---- Loading ---------------------------------------------------------------

/** GET one page of a list. */
function fetchPage(params: URLSearchParams, limit: number, cursor: string | null) {
  params.set("limit", String(limit));
  if (cursor) params.set("cursor", cursor);
  return getJSON<TransactionList>("/api/transactions?" + params);
}

/** GET every page of a list; it stops early once the result will be dropped. */
async function fetchAll(params: URLSearchParams, isWanted: () => boolean) {
  const all: Transaction[] = [];
  let cursor: string | null = null;
  for (;;) {
    const answer = await fetchPage(params, 1000, cursor);
    if (!answer.res.ok) return answer;
    all.push(...answer.body.transactions);
    cursor = answer.body.next_cursor;
    if (!cursor || !isWanted()) return { res: answer.res, body: { ...answer.body, transactions: all, count: all.length } };
  }
}

// All planned rows, soonest first (the API lists newest first).
async function fetchPlanned(isWanted: () => boolean) {
  const answer = await fetchAll(apiQuery(), isWanted);
  if (answer.res.ok) answer.body.transactions.reverse().sort((a, b) => Date.parse(a.spent_at) - Date.parse(b.spent_at));
  return answer;
}

// When it can't be told, the answer is yes: the list must not say that there
// is no data when there may be some.
async function hasTransactions() {
  try {
    const { res, body } = await fetchPage(new URLSearchParams(), 1, null);
    return !res.ok || body.transactions.length > 0;
  } catch (_) { return true; }
}

const refusedText = ({ error, fields }: Partial<ApiError>, status: number) =>
  (error || `Failed (${status})`) + (fields ? ": " + Object.values(fields).join("; ") : "");

function showPage({ transactions, next_cursor }: TransactionList, highlightUID?: string | null) {
  addRows(transactions, { highlightUID, showsPosting: showsPlanned(), onConfirm: confirmFromList });
  loaded = loaded.concat(transactions);
  nextCursor = next_cursor || null;
  statusEl.textContent = statusText();
  allDatesBtn.hidden = !!loaded.length || showsPlanned() || !!searchText() || isAccountEmpty || !hasRange();
  showLoadMore(!!nextCursor);
  renderTotals(loaded, showsPlanned());
}

function showLoadMore(isOffered: boolean) {
  loadMoreBtn.hidden = !isOffered;
  loadMoreBtn.disabled = false;
  loadMoreBtn.textContent = "Load more";
}

async function loadList(highlightUID?: string | null) {
  const isCurrent = visits.begin();
  statusEl.textContent = "Loading…";
  loadMoreBtn.hidden = true;
  allDatesBtn.hidden = true;
  try {
    const [{ res, body }] = await Promise.all([
      showsPlanned() ? fetchPlanned(isCurrent) : fetchPage(apiQuery(), PAGE_SIZE, null),
      loadCategories(),
      loadCurrencies(), // cached; flags for the Currency column
    ]);
    if (!isCurrent()) return;
    if (!res.ok) {
      statusEl.textContent = refusedText(body, res.status);
      return;
    }
    const accountEmpty = !showsPlanned() && !body.transactions.length && !(await hasTransactions());
    if (!isCurrent()) return;
    isAccountEmpty = accountEmpty;
    clearRows();
    loaded = [];
    showPage(body, highlightUID);
  } catch (err) {
    if (isCurrent()) statusEl.textContent = "Failed to load transactions: " + errText(err);
  }
}

// Appends the next page. A filter change or reload meanwhile discards the
// result.
async function loadMore() {
  if (!nextCursor) return;
  const isCurrent = visits.join();
  const fail = (text: string) => {
    statusEl.textContent = text;
    showLoadMore(true);
  };
  loadMoreBtn.disabled = true;
  loadMoreBtn.textContent = "Loading…";
  try {
    const { res, body } = await fetchPage(apiQuery(), PAGE_SIZE, nextCursor);
    if (!isCurrent()) return;
    if (res.ok) showPage(body);
    else fail(refusedText(body, res.status));
  } catch (err) {
    if (isCurrent()) fail("Failed to load more transactions: " + errText(err));
  }
}

// How many planned transactions are past their date, on the Planned link of
// both views, whatever the filters. Without it the list works the same.
const pastCounts = requestTracker();
async function loadPastCount() {
  const isCurrent = pastCounts.begin();
  let pastCount = 0;
  try {
    const { res, body } = await fetchAll(new URLSearchParams({ status: "planned", to: new Date().toISOString() }), isCurrent);
    if (res.ok) pastCount = body.transactions.length;
  } catch (_) { /* no count */ }
  if (!isCurrent()) return;
  const badge = $("#tx-past");
  badge.textContent = pastCount === 1 ? "1 past its date" : `${pastCount} past their date`;
  badge.hidden = pastCount === 0;
}

function refresh() {
  loadPastCount();
  return loadList();
}

/** Brings the list up to date if it is the open page. */
export function refreshIfOpen(): void { if (!$("#view-transactions").hidden) refresh(); }

// ---- Status line -----------------------------------------------------------

function statusText() {
  const planned = showsPlanned();
  if (!loaded.length) return emptyText(planned);
  if (planned) return `${countOf(loaded.length, "planned transaction")}, soonest first.`;
  if (nextCursor) return `Showing the ${loaded.length} most recent transactions, newest first.`;
  return `${countOf(loaded.length, "transaction")}, newest first.`;
}

function emptyText(planned: boolean) {
  // Explain what search looks at, now the placeholder no longer does (issue #283).
  if (searchText()) {
    return `No ${planned ? "planned " : ""}transactions match the search. Every word must appear in the note, a balance name, the category, the type, a currency or the import reference; a number also matches the amount. Try fewer words or a wider date range.`;
  }
  if (!planned) return isAccountEmpty ? "No transactions yet." : noMatchText();
  return hasRange() || chosenType()
    ? "No planned transactions match these filters."
    : "Nothing planned. To plan a transaction, add one with a date that is still to come.";
}

// The account has transactions, but none of the type or dates (issue #395).
// The filters show the dates.
function noMatchText() {
  const type = chosenType();
  return `No ${type ? TRANSACTION_TYPE_LABEL[type] + " " : ""}transactions${hasRange() ? " during this period" : ""}.`;
}

// ---- Confirm ---------------------------------------------------------------

function confirmFromList(transaction: Transaction) {
  const what = `${transaction.amount} ${transaction.currency}`;
  // The row is gone afterwards, so the message takes the focus.
  const showResult = (text: string, bad: boolean) => {
    showFlash(FLASH, text, { bad })?.focus();
    refresh();
  };
  openConfirm({
    transaction,
    onPosted: (saved) => showResult(confirmedText(saved), false),
    onGone: (status) => showResult(status === 404
      ? `Not confirmed: ${what} no longer exists (it may have been deleted).`
      : `Not confirmed: ${what} was changed after this list was loaded (in another tab or by someone else). The list now shows the latest values; check them, then confirm again.`, true),
    onLate: refreshIfOpen,
  });
}

// ---- Init ------------------------------------------------------------------

loadMoreBtn.addEventListener("click", loadMore);
onFilterChange(() => {
  hideFlash(FLASH);
  loadList();
});
// The button is hidden by the reload, so the focus moves to the text above it.
allDatesBtn.addEventListener("click", () => statusEl.focus());
route(LIST, { view: "#view-transactions", section: "transactions", title: "", enter: (_params, query) => enter(query) });
