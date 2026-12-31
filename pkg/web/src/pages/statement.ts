// Parts of a balance's list of transactions, shown on its own page
// (/balances/<uid>) and in the balance transactions report.
import type { BalanceKind, ReportBalanceEntry, ReportBalanceRef } from "../api";
import { el } from "../lib/dom";
import { fmtAmount } from "../lib/format";

/** What a balance's amount is called. */
export const amountName = (kind: BalanceKind): "Debt" | "Balance" => (kind === "liability" ? "Debt" : "Balance");

export interface SummaryItem {
  label: string;
  value: string;
  className?: string;
  /** Shown under the value. */
  more?: HTMLElement[];
}

export function summaryList(items: SummaryItem[]): HTMLDListElement {
  const list = el("dl", "report-summary");
  for (const { label, value, className, more = [] } of items) {
    const valueEl = el("dd", className, value);
    valueEl.append(...more);
    const item = el("div");
    item.append(el("dt", "muted", label), valueEl);
    list.append(item);
  }
  return list;
}

/** "from Salary account" or "to Rent": the other side of an entry; "" without one. */
export const counterpartyText = ({ counterparty, money_in }: ReportBalanceEntry): string =>
  (counterparty ? (money_in ? "from " : "to ") + counterparty : "");

/** The Details cell: category, other side, foreign amount and note. */
export function detailsCell(entry: ReportBalanceEntry, balance: ReportBalanceRef): HTMLTableCellElement {
  const details = el("td", "details");
  const category = entry.category_name || (entry.category_uid ? "(unknown category)" : "");
  const summary = [category, counterpartyText(entry)].filter(Boolean).join(" · ");
  if (summary) details.append(el("span", "", summary));
  if (entry.currency !== balance.currency) details.append(el("span", "muted foreign-amt", `${fmtAmount(entry.amount)} ${entry.currency}`));
  if (entry.note) details.append(el("span", "muted note-line", entry.note));
  return details;
}
