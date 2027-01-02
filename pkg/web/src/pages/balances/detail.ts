// A balance's transactions (/balances/<uid>, issue #175): every transaction
// that moved it (GET /api/reports/balance-transactions), newest first, with
// money in / out and the amount after each one. The only filter is a date
// range, kept in the URL (?from=YYYY-MM-DD&to=YYYY-MM-DD); without one it
// defaults to the shared remembered range or the current month (listRange).
import type { BalanceTransactionsReport, ReportBalanceEntry, ReportBalanceRef } from "../../api";
import { currencyText, loadCurrencies } from "../../lib/currencies";
import { listRange, rememberRange } from "../../lib/date-range";
import { dayBounds, fmtDateTime, fmtDay } from "../../lib/dates";
import { isZero } from "../../lib/decimal";
import { $, $button, $form, $input, $link, cell, el, fillTable, scrollable } from "../../lib/dom";
import { hideFlash, takeFlash } from "../../lib/flash";
import { countOf, fmtAmount, fmtBalance } from "../../lib/format";
import { BALANCE_TYPE_LABEL, TRANSACTION_TYPE_LABEL, isServerRecorded } from "../../lib/labels";
import { getJSON, networkError, refusal } from "../../lib/request";
import { replaceQuery, returnToList, route, setTitle } from "../../lib/router";
import type { RouteParams } from "../../lib/router";
import { share, transactionShareInfo } from "../../lib/share";
import { actionsCell, rowMenu } from "../../widgets/row-menu";
import { amountName, counterpartyText, detailsCell, summaryList } from "../statement";
import { balanceShareInfo } from "./share";
import { visits } from "./visits";

const fromInput = $input("#bd-from");
const toInput = $input("#bd-to");
const reportBody = $("#bd-body");
const statusEl = $("#bd-status");
let balanceUID = "";

function rangeText(from: string, to: string) {
  if (from && to) return `${fmtDay(from)} – ${fmtDay(to)}`;
  if (from) return `from ${fmtDay(from)}`;
  if (to) return `until ${fmtDay(to)}`;
  return "all time";
}

function enter({ uid = "" }: RouteParams, query: URLSearchParams) {
  balanceUID = uid;
  // URL range, else the range last applied on a transaction list (24 h),
  // else the current month (issue #183).
  const range = listRange(query);
  fromInput.value = range.from;
  toInput.value = range.to;
  $("#bd-title").textContent = "Balance";
  $("#bd-meta").textContent = "";
  $link("#bd-edit").hidden = true;
  $link("#bd-add-tx").hidden = true;
  // Back from editing one of its transactions (or the balance itself).
  return load(takeFlash(["transactions", "balances"], "balance-detail"));
}

async function load(highlightUID?: string | null) {
  const isCurrent = visits.begin();
  const from = fromInput.value, to = toInput.value;
  reportBody.replaceChildren();
  if (from && to && from > to) {
    statusEl.textContent = "“To” must not be earlier than “From”.";
    return;
  }
  statusEl.textContent = "Loading…";
  // Whole days in the viewer's time zone.
  const params = new URLSearchParams({ balance_uid: balanceUID });
  for (const [name, bound] of Object.entries(dayBounds(from, to))) if (bound) params.set(name, bound);
  try {
    const [{ res, body }] = await Promise.all([getJSON<BalanceTransactionsReport>("/api/reports/balance-transactions?" + params), loadCurrencies()]);
    if (!isCurrent()) return;
    if (!res.ok) {
      statusEl.textContent = res.status === 404 ? "This balance does not exist (it may have been deleted)."
        : refusal(body, `Could not load transactions (${res.status})`);
      return;
    }
    render(body, from, to, highlightUID);
  } catch (err) {
    if (isCurrent()) statusEl.textContent = networkError(err);
  }
}

function render(report: BalanceTransactionsReport, from: string, to: string, highlightUID?: string | null) {
  const { balance } = report;
  const period = rangeText(from, to);
  renderHeading(balance, period);
  reportBody.append(summaryOf(report, period));

  const entries = (report.transactions || []).slice().reverse(); // newest first
  if (!entries.length) {
    statusEl.textContent = from || to ? "No transactions in this period." : "No transactions use this balance yet.";
    return;
  }
  statusEl.textContent = `${countOf(entries.length, "transaction")}, newest first.`;
  const table = el("table", "statement stack-table");
  table.id = "bd-table";
  fillTable(table,
    [["Date"], ["Type"], ["Details"], ["In", "num"], ["Out", "num"], [amountName(balance.kind), "num"], ["", "col-actions", "Actions"]],
    entries.map((entry) => entryRow(entry, balance, entry.uid === highlightUID)));
  reportBody.append(scrollable(table));
}

function renderHeading(balance: ReportBalanceRef, period: string) {
  setTitle(balance.name);
  $("#bd-title").textContent = balance.name;
  $("#bd-meta").textContent = `${BALANCE_TYPE_LABEL[balance.type] || balance.type}${balance.hidden ? " (hidden)" : ""} · ${currencyText(balance.currency)} · ` +
    `${amountName(balance.kind)} now ${fmtBalance(balance.amount)}`;
  const uid = encodeURIComponent(balance.uid);
  // Add a transaction with this balance preselected (issue #235).
  for (const [selector, href] of [["#bd-edit", `/balances/${uid}/edit`], ["#bd-add-tx", `/transactions/new?balance=${uid}`]]) {
    $link(selector).href = href;
    $link(selector).hidden = false;
  }
  // Share this page (issue #247), with the date range in the link.
  const shareBtn = $button("#bd-share");
  shareBtn.hidden = false;
  shareBtn.onclick = () => share(shareBtn, balanceShareInfo(balance, balance.amount, location.href, period));
}

// Money in or out with its sign (issue #280); none on zero, "" when there is no amount.
const signedAmount = (amount: string | null, sign: "+" | "−") => (isZero(amount) ? "" : sign) + fmtAmount(amount);

function summaryOf({ balance: { kind }, opening_amount, closing_amount, money_in, money_out }: BalanceTransactionsReport, period: string) {
  const isDebt = kind === "liability";
  const name = amountName(kind).toLowerCase(), className = isDebt ? "debt-text" : "";
  return summaryList([
    { label: "Period", value: period },
    { label: `Opening ${name}`, value: fmtBalance(opening_amount), className },
    { label: isDebt ? "In (payments)" : "Money in", value: signedAmount(money_in, "+"), className: "pos-text" },
    { label: isDebt ? "Out (charges)" : "Money out", value: signedAmount(money_out, "−") },
    { label: `Closing ${name}`, value: fmtBalance(closing_amount), className },
  ]);
}

// Here the sign is the effect on this balance, so a transfer or debt
// repayment has one too, unlike in the transactions list. Rows recorded by
// the server are records, not money moving: quiet, and the column alone says
// which way they went (issues #280, #281).
function entryRow(entry: ReportBalanceEntry, balance: ReportBalanceRef, highlighted: boolean) {
  const row = el("tr");
  row.dataset.uid = entry.uid;
  const isRecord = isServerRecorded(entry.type);
  row.classList.toggle("just-saved", highlighted);
  row.classList.toggle("setup-row", isRecord);
  row.append(
    cell(fmtDateTime(entry.spent_at), "time"),
    cell(TRANSACTION_TYPE_LABEL[entry.type] || entry.type, "type"),
    detailsCell(entry, balance),
    isRecord ? cell(fmtAmount(entry.money_in), "num") : cell(signedAmount(entry.money_in, "+"), "num pos-text"),
    cell(isRecord ? fmtAmount(entry.money_out) : signedAmount(entry.money_out, "−"), "num"),
    cell(fmtBalance(entry.amount_after), balance.kind === "liability" ? "num debt-text" : "num"),
    // One actions menu (issue #276); Delete is on the edit page.
    actionsCell(rowMenu({
      editHref: `/transactions/${encodeURIComponent(entry.uid)}/edit`,
      shareInfo: () => transactionShareInfo(entry, { details: [`on “${balance.name}”`, counterpartyText(entry), entry.category_name] }),
      label: `Actions for ${entry.amount} ${entry.currency}${entry.note ? ", " + entry.note : ""}`,
    })),
  );
  return row;
}

function applyFilter() {
  const from = fromInput.value, to = toInput.value;
  rememberRange(from, to);
  replaceQuery(new URLSearchParams({ ...(from ? { from } : {}), ...(to ? { to } : {}) }));
  hideFlash("balance-detail");
  load();
}

// ---- Init ------------------------------------------------------------------

$form("#bd-filter-form").addEventListener("submit", (ev) => { ev.preventDefault(); applyFilter(); });
$button("#bd-clear").addEventListener("click", () => {
  fromInput.value = "";
  toInput.value = "";
  applyFilter();
});
// Imported after form.ts so that "new" in /balances/new is never taken for a uid.
route("/balances/:uid", {
  view: "#view-balance-detail", section: "balances", title: "Balance", enter,
  onEscape: () => returnToList("/balances"),
});
