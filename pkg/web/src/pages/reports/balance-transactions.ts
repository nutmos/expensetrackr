// Balance transactions (issue #160). One balance: its statement. Several: a
// summary table with a row per balance, then each statement. Export PDF
// prints the statements (the print stylesheet keeps only the report, each
// statement on its own page) so the browser saves them as PDF.
import type { BalanceTransactionsReport, ReportBalanceEntry, ReportBalanceRef } from "../../api";
import { currencyText, loadCurrencies } from "../../lib/currencies";
import type { DateRange } from "../../lib/date-range";
import { fmtDateTime, setDateRange, toDay } from "../../lib/dates";
import { cell, el, fillTable, scrollable } from "../../lib/dom";
import { fmtAmount, fmtSigned } from "../../lib/format";
import { BALANCE_TYPE_LABEL, transactionTypeText } from "../../lib/labels";
import { mapLimit } from "../../lib/request";
import { amountName, detailsCell, summaryList } from "../statement";
import { balancePicker } from "./balance-picker";
import { closedTable, exportBtn, getReport, loadReport, reportBody, showStatus, smallNote, statementHead, visits } from "./page";
import { rangeForm, rangeText } from "./range-form";

export const FETCH_AT_ONCE = 6;

const picker = balancePicker("#rb-balance");
const form = rangeForm("rb", { load, query: picker.query, isReady: picker.isReady });
let printable: { name: string; range: DateRange } | null = null; // what is on the page, for the PDF's file name
const openedUIDs = new Set<string>(); // balances whose transactions were opened; kept while the filters change

export async function enter(query: URLSearchParams) {
  clearPrintable();
  openedUIDs.clear();
  form.setFromURL(query);
  await picker.enter(query, form);
}

function clearPrintable() {
  printable = null;
  exportBtn.disabled = true;
}

function statementURL(uid: string, { from, to }: DateRange) {
  const params = new URLSearchParams({ balance_uid: uid });
  setDateRange(params, from, to); // whole days in this device's time zone
  return "/api/reports/balance-transactions?" + params;
}

async function load() {
  clearPrintable();
  const uids = picker.uids(), range = form.range();
  if (!uids.length) {
    visits.cancel();
    picker.showNothingChosen();
    return;
  }
  const reports = uids.length === 1 ? await loadOne(uids[0], range) : await loadMany(uids, range);
  if (!reports) return;
  const period = rangeText(range.from, range.to);
  if (reports.length > 1) reportBody.append(...overview(reports, period));
  reportBody.append(...reports.map((report) => statement(report, period)), smallNote(`Generated ${fmtDateTime(new Date())}`, "report-printed"));
  printable = { name: reports.length === 1 ? reports[0].balance.name : `${reports.length} balances`, range };
  exportBtn.disabled = false;
}

async function loadOne(uid: string, range: DateRange) {
  const report = await loadReport<BalanceTransactionsReport>(statementURL(uid, range));
  return report && [report];
}

async function loadMany(uids: string[], range: DateRange) {
  const isCurrent = visits.begin();
  await loadCurrencies();
  if (!isCurrent()) return null;
  showStatus("Loading…");
  const results = await mapLimit(uids, FETCH_AT_ONCE, (uid) => getReport<BalanceTransactionsReport>(statementURL(uid, range)));
  if (!isCurrent()) return null;
  const failed = results.findIndex((result) => result.error);
  showStatus(failed < 0 ? "" : `${picker.nameOf(uids[failed])}: ${results[failed].error}`);
  return failed < 0 ? results.flatMap(({ body }) => body ?? []) : null;
}

// A row per balance, each in its own currency (never added up).
function overview(reports: BalanceTransactionsReport[], period: string) {
  const table = el("table", "statement statement-overview stack-table");
  fillTable(table,
    [["Balance"], ["Currency"], ["Opening", "num"], ["In", "num"], ["Out", "num"], ["Closing", "num"], ["Transactions", "num"]],
    reports.map((report) => {
      const { balance } = report;
      const row = el("tr");
      row.append(
        cell(`${balance.name}${balance.kind === "liability" ? " (debt)" : ""}`),
        cell(balance.currency),
        cell(fmtSigned(report.opening_amount), "num"),
        cell(fmtAmount(report.money_in), "num pos-text"),
        cell(fmtAmount(report.money_out), "num neg-text"),
        cell(fmtSigned(report.closing_amount), "num"),
        cell(String(report.count), "num"),
      );
      return row;
    }));
  return [statementHead(`${reports.length} balances`, el("p", "report-range muted print-only", `Period: ${period}`)), scrollable(table)];
}

// One balance's statement: heading, summary and table of transactions, which
// is closed until asked for (issue #508).
function statement(report: BalanceTransactionsReport, period: string) {
  const { balance } = report;
  const isDebt = balance.kind === "liability";
  const name = amountName(balance.kind);
  const about = el("p", "report-range muted", BALANCE_TYPE_LABEL[balance.type] || balance.type);
  about.append(el("span", "print-only", ` · Period: ${period}`));

  const parent = el("section", "report-statement");
  parent.append(
    statementHead(`${balance.name} · ${currencyText(balance.currency)}`, about),
    summaryList([
      { label: `Opening ${name.toLowerCase()}`, value: fmtSigned(report.opening_amount) },
      { label: isDebt ? "In (payments)" : "Money in", value: fmtAmount(report.money_in), className: "pos-text" },
      { label: isDebt ? "Out (charges)" : "Money out", value: fmtAmount(report.money_out), className: "neg-text" },
      { label: `Closing ${name.toLowerCase()}`, value: fmtSigned(report.closing_amount) },
      { label: "Transactions", value: String(report.count) },
    ]),
  );
  const entries = report.transactions || [];
  if (!entries.length) {
    parent.append(el("p", "group-empty", "No transactions in this period."));
    return parent;
  }
  const table = el("table", "statement stack-table");
  fillTable(table,
    [["Date"], ["Type"], ["Details"], ["In", "num"], ["Out", "num"], [name, "num"]],
    entries.map((entry) => entryRow(entry, balance)),
    totalsRow(report));
  const details = closedTable("Show transactions", "statement-transactions", table);
  details.open = openedUIDs.has(balance.uid);
  details.addEventListener("toggle", () => {
    if (details.open) openedUIDs.add(balance.uid);
    else openedUIDs.delete(balance.uid);
  });
  parent.append(details);
  return parent;
}

function entryRow(entry: ReportBalanceEntry, balance: ReportBalanceRef) {
  const row = el("tr");
  row.append(
    cell(fmtDateTime(entry.spent_at), "time"),
    cell(transactionTypeText(entry.type), "type"),
    detailsCell(entry, balance),
    cell(fmtAmount(entry.money_in), "num pos-text"),
    cell(fmtAmount(entry.money_out), "num neg-text"),
    cell(fmtSigned(entry.amount_after), "num"),
  );
  return row;
}

function totalsRow({ money_in, money_out, closing_amount }: BalanceTransactionsReport) {
  const row = el("tr");
  row.append(el("th", "", "Total"), el("th"), el("th"),
    el("th", "num", fmtAmount(money_in)), el("th", "num", fmtAmount(money_out)), el("th", "num", fmtSigned(closing_amount)));
  return row;
}

// Export PDF: the browser's print dialog ("Save as PDF"); style.css's
// print rules keep only the report. The document title is the suggested
// file name while printing. A real PDF is made by the browser, so names and
// notes in any script (e.g. Thai) come out right with no server-side fonts.
exportBtn.addEventListener("click", () => {
  if (!printable) return;
  const { name, range: { from, to } } = printable;
  const pageTitle = document.title;
  document.title = `${name} transactions ${from || "start"} to ${to || toDay(new Date())}`.replace(/[\\/:*?"<>|]+/g, "-");
  window.addEventListener("afterprint", () => { document.title = pageTitle; }, { once: true });
  window.print();
});

// A printed statement always lists its transactions: open the closed tables
// for the print (Export PDF or the browser's own command), then close them.
let openedForPrint: HTMLDetailsElement[] = [];
window.addEventListener("beforeprint", () => {
  const closed = reportBody.querySelectorAll<HTMLDetailsElement>("details.statement-transactions:not([open])");
  openedForPrint.push(...closed);
  for (const details of closed) details.open = true;
});
window.addEventListener("afterprint", () => {
  for (const details of openedForPrint) details.open = false;
  openedForPrint = [];
});
