// The list has one <tbody> per day, headed by the date and that day's spent
// total (issue #282); rows show only the time.
import type { Transaction } from "../../../api";
import { currencyText } from "../../../lib/currencies";
import { fmtDay, toDay } from "../../../lib/dates";
import { $table, cell, el } from "../../../lib/dom";
import { transactionRow } from "./row";
import type { RowOptions } from "./row";
import { sumByCurrency, totalText } from "./totals";

/** The rows of one day and the cells of its heading. */
interface DayGroup {
  body: HTMLTableSectionElement;
  transactions: Transaction[];
  spentCell: HTMLTableCellElement;
  currencyCell: HTMLTableCellElement;
}

const table = $table("#transaction-table");
const groups = new Map<string, DayGroup>(); // by "YYYY-MM-DD", "" = unknown

export function clearRows(): void {
  for (const { body } of groups.values()) body.remove();
  groups.clear();
}

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
/** "Sat 20 Dec", with the year when it isn't the current one. */
function dayTitle(day: string, date: Date) {
  const isThisYear = date.getFullYear() === new Date().getFullYear();
  return `${WEEKDAYS[date.getDay()]} ${fmtDay(day, !isThisYear).replace(/^0/, "")}`;
}

// The heading row: the date over Time and Type, the day's spent total over
// Amount and Currency (one line per currency).
function addGroup(day: string, date: Date, showsPosting: boolean): DayGroup {
  const heading = el("th");
  heading.scope = "rowgroup";
  heading.colSpan = 2;
  if (day) {
    const time = el("time", "", dayTitle(day, date));
    time.dateTime = day;
    heading.append(time);
  } else heading.textContent = "Unknown date";
  const spentCell = cell("", "num day-spent"), currencyCell = cell("", "day-cur"), restCell = cell("", "day-rest");
  restCell.colSpan = showsPosting ? 5 : 4;
  const headingRow = el("tr", "day-head");
  headingRow.append(heading, spentCell, currencyCell, restCell);
  const body = el("tbody", "day");
  body.append(headingRow);
  table.append(body);
  const group = { body, transactions: [], spentCell, currencyCell };
  groups.set(day, group);
  return group;
}

function showSpent({ transactions, spentCell, currencyCell }: DayGroup, planned: boolean) {
  const sums = [...sumByCurrency(transactions, "expense")];
  spentCell.replaceChildren(...sums.map(([, { expense, places }], i) => {
    const total = el("span", "", totalText("−", expense, places));
    if (i === 0) total.prepend(el("span", "day-spent-label", planned ? "Planned" : "Spent"), " ");
    return total;
  }));
  currencyCell.replaceChildren(...sums.map(([currency]) => el("span", "", currencyText(currency))));
  spentCell.title = sums.length ? `${planned ? "Planned spending" : "Spent"} on this day in the loaded rows: expenses, debt interest and fees, and asset sale losses` : "";
}

export interface RowsOptions extends Omit<RowOptions, "highlighted"> {
  /** uid of the row that was just saved. */
  highlightUID?: string | null;
}

/** Adds rows to their days. The list is in order, so a later page can continue the last day. */
export function addRows(transactions: Transaction[], { highlightUID, ...options }: RowsOptions): void {
  const changed = new Set<DayGroup>();
  for (const transaction of transactions) {
    const date = new Date(transaction.spent_at);
    const day = isNaN(date.getTime()) ? "" : toDay(date);
    const group = groups.get(day) ?? addGroup(day, date, options.showsPosting);
    group.transactions.push(transaction);
    group.body.append(transactionRow(transaction, { ...options, highlighted: transaction.uid === highlightUID }));
    changed.add(group);
  }
  for (const group of changed) showSpent(group, options.showsPosting);
}
