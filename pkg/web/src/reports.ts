// Reports page (issue #136): /reports/<id>, read-only summaries drawn as
// horizontal bar charts (plain DOM; bar widths set through el.style, which
// the Content Security Policy allows). Each currency is its own section;
// income & expenses and assets & liabilities also start with an "All
// currencies" section converted into the base currency (issue #245), and
// balance movement is one section in the base currency (issue #381).
//
// To add a report: add it to REPORTS (id = the API's report id, the URL is
// /reports/<id>), add its #report-<id> block to index.html and its id to
// report.Catalog in pkg/report.
import type {
  ApiError, AssetsLiabilitiesReport, Balance, BalanceList, BalanceMovementReport, BalanceTransactionsReport, BalanceType, BudgetsReport,
  ExchangeRate, IncomeExpenseReport, InvestmentSummaryReport, Reply, ReportBalanceRef, ReportConversion, ReportCurrencyFlow, ReportCurrencyPosition,
  ReportInvestmentAsset, ReportInvestmentFigures, ReportInvestmentTotals, ReportMovementPoint, ReportProjectedPoint, TransactionType,
} from "./api";
import { $, $button, $form, $input, $select, errText } from "./dom";
import { Multiselect } from "./multiselect";
import { App } from "./router";
import type { DateRange } from "./router";

declare global {
  interface HTMLSelectElement {
    /** Set by setBalanceOptions: the balances offered. */
    _balances?: Balance[];
  }
}

interface Report {
  id: string;
  title: string;
  enter: (query: URLSearchParams) => Promise<void>;
}

/** One bar: amount is a decimal string (null = unavailable), cls a .bar-* class. */
interface BarRow {
  label: string;
  sub?: string;
  amount: string | null;
  cls?: string;
  note?: string;
}

type Interval = BalanceMovementReport["interval"];
type Period = Pick<ReportMovementPoint, "date" | "end_date">;

/** A movement as shown: in the base currency, with the balance's own amounts in original when they differ. */
interface MovementView extends BalanceMovementReport {
  original?: BalanceMovementReport;
}

/** One line of a chart; points match the chart's periods (null = a gap). */
interface ChartSeries {
  name: string;
  currency: string;
  liability: boolean;
  cls: string;
  area?: boolean;
  points: (ReportMovementPoint | null)[]; // may stop before the last period
  projected: (ReportProjectedPoint | null)[]; // drawn dashed; empty without planned transactions
}

interface ChartSpec {
  interval: Interval;
  periods: Period[];
  series: ChartSeries[];
  label: string;
}

/** A fetched report, or why it could not be loaded. */
type Loaded<T> = { body: T; error?: undefined } | { body?: undefined; error: string };

const { fmtAmount, fmtDay } = App;

const REPORTS: Report[] = [
  { id: "income-expense", title: "Income & expenses", enter: enterIncomeExpense },
  { id: "assets-liabilities", title: "Assets & liabilities", enter: enterAssetsLiabilities },
  { id: "balance-transactions", title: "Balance transactions", enter: enterBalanceTransactions },
  { id: "balance-movement", title: "Balance movement", enter: enterBalanceMovement },
  { id: "budgets", title: "Budgets", enter: enterBudgets },
  { id: "investment-summary", title: "Investments", enter: enterInvestments },
];

const TX_TYPE_LABEL: Record<TransactionType, string> = {
  expense: "Expense", income: "Income", transfer: "Transfer", asset_purchase: "Asset purchase",
  return_on_investment: "Return on investment", asset_sale: "Asset sale", repay_debt: "Repay debt", balance_adjustment: "Balance adjustment", beginning_balance: "Beginning balance",
};
const TYPE_GROUP: Record<BalanceType, string> = {
  payment_account: "Payment accounts", credit_card: "Credit cards",
  other_asset: "Other assets", other_liability: "Other liabilities",
};

const TYPE_LABEL: Record<BalanceType, string> = {
  payment_account: "Payment account", credit_card: "Credit card",
  other_asset: "Other asset", other_liability: "Other liability",
};

const bodyEl = $("#report-body");
const statusEl = $("#report-status");
let gen = 0; // ignores responses of a report page we already left

function currentReport(myGen: number) {
  return myGen === gen && !$("#view-reports").hidden;
}

// ---- Small helpers ---------------------------------------------------------

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls?: string, text?: string): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

const pad = (n: number) => String(n).padStart(2, "0");
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
// A YYYY-MM-DD query parameter, or "" when missing or malformed.
function dateParam(query: URLSearchParams, name: string) {
  const v = query.get(name) || "";
  return /^\d{4}-\d{2}-\d{2}$/.test(v) ? v : "";
}

// Amounts are exact decimal strings from the API; Number() is used only to
// size the bars.
const num = (s: string) => Math.abs(Number(s)) || 0;
const isNeg = (s: string) => String(s).startsWith("-");
const isZero = App.isZero;
const signed = (s: string) => (isNeg(s) ? "−" + fmtAmount(String(s).slice(1)) : isZero(s) ? fmtAmount(s) : "+" + fmtAmount(s));

// A horizontal bar chart. rows: [{label, sub, amount, cls, note}]; bars are
// sized against the largest |amount| (or opts.max). A negative amount
// (overdrawn account, card in credit, loss) is drawn hatched. signed: gains
// also get their "+".
function barChart(rows: BarRow[], opts: { label?: string; max?: number; signed?: boolean } = {}) {
  const chart = el("div", "bar-chart");
  if (opts.label) chart.setAttribute("aria-label", opts.label);
  chart.setAttribute("role", "list");
  const max = opts.max || Math.max(0, ...rows.map((r) => num(r.amount ?? "0")));
  for (const r of rows) {
    const row = el("div", "bar-row");
    row.setAttribute("role", "listitem");
    const label = el("div", "bar-label");
    label.append(el("span", "bar-name", r.label));
    if (r.sub) label.append(el("span", "bar-sub muted", r.sub));
    const track = el("div", "bar-track");
    const value = el("div", "bar-value");
    if (r.amount === null) {
      track.classList.add("bar-unknown");
      value.append(el("span", "bar-amount", "—"));
    } else {
      const fill = el("div", "bar-fill " + (r.cls || "") + (isNeg(r.amount) ? " bar-neg" : ""));
      const pct = max > 0 ? (num(r.amount) / max) * 100 : 0;
      fill.style.width = (pct > 0 && pct < 0.5 ? 0.5 : pct) + "%";
      track.append(fill);
      value.append(el("span", "bar-amount", opts.signed ? signed(r.amount) : fmtNeg(r.amount)));
    }
    if (r.note) value.append(el("span", "bar-note muted", r.note));
    row.title = `${r.label}${r.sub ? " (" + r.sub + ")" : ""}: ${r.amount ?? "—"}${r.note ? " · " + r.note : ""}`;
    row.append(label, track, value);
    chart.append(row);
  }
  return chart;
}

function currencySection(code: string, before = "") {
  const sec = el("section", "report-currency");
  sec.append(el("h3", "report-cur", before + App.currencyText(code)));
  return sec;
}

// One currency of a report. Under a combined section it is detail: one line
// of figures that opens to the whole section (issue #327). figures: [label,
// text, class].
function currencyDetail(code: string, collapsed: boolean, figures: [string, string, string?][], fill: (sec: HTMLElement) => void) {
  if (!collapsed) {
    const sec = currencySection(code);
    fill(sec);
    return sec;
  }
  const det = el("details", "report-currency report-detail");
  const line = el("summary");
  line.append(el("h3", "report-cur", App.currencyText(code)));
  const figs = el("span", "report-figures");
  for (const [label, text, cls] of figures) {
    const fig = el("span", "report-figure");
    fig.append(el("span", "muted", label), " ", el("strong", cls || "", text));
    figs.append(fig, " ");
  }
  line.append(figs);
  det.append(line);
  fill(det);
  return det;
}

const netCls = (s: string) => (isNeg(s) ? "neg-text" : isZero(s) ? "" : "pos-text");

// Where rates came from, for the notes under converted amounts.
const RATE_SOURCES: Partial<Record<string, string>> = { frankfurter: "European Central Bank via Frankfurter", currency_api: "currency-api" };

// "1 USD = 33.615 THB (06 Oct 2026)" per pair; a pair converted at several
// daily rates is summarized as its range ("1 USD = 33.1–34.0 THB, 12
// daily rates from 01 Oct 2026 to 31 Oct 2026"). Then the sources.
function ratesText(rates: ExchangeRate[]) {
  const pairs = new Map<string, ExchangeRate[]>();
  for (const r of rates) {
    const k = `${r.from} ${r.to}`;
    const list = pairs.get(k);
    if (list) list.push(r);
    else pairs.set(k, [r]);
  }
  const parts = [];
  for (const list of pairs.values()) {
    const { from, to } = list[0];
    if (list.length === 1) {
      parts.push(`1 ${from} = ${list[0].rate} ${to} (${fmtDay(list[0].date)})`);
      continue;
    }
    const byRate = [...list].sort((a, b) => Number(a.rate) - Number(b.rate));
    const dates = list.map((r) => r.date).sort();
    const lo = byRate[0].rate, hi = byRate[byRate.length - 1].rate;
    parts.push(`1 ${from} = ${lo === hi ? lo : `${lo}–${hi}`} ${to} (${list.length} daily rates from ${fmtDay(dates[0])} to ${fmtDay(dates[dates.length - 1])})`);
  }
  const sources = [...new Set(rates.map((r) => RATE_SOURCES[r.source] || r.source))];
  return `${parts.join(" · ")}. Source: ${sources.join(", ")}.`;
}

// The "All currencies" section (issue #245): body.combined is every
// currency converted into body.conversion.currency. Shown only when the
// report has more than one currency, or one other than the target. When a
// rate is missing, a note says so instead.
function combinedSection<T>(
  body: { combined: T | null; conversion: ReportConversion | null; currencies: { currency: string }[] },
  rateWhen: string,
): { sec: HTMLElement; data: T; note: HTMLElement } | { sec: HTMLElement; data: null } | null {
  const conv = body.conversion, list = body.currencies || [];
  if (!conv) return null;
  if (list.length === 1 && list[0].currency === conv.currency) return null;
  const sec = el("section", "report-currency report-combined");
  sec.append(el("h3", "report-cur", `All currencies · in ${App.currencyText(conv.currency)}`));
  if (!body.combined) {
    sec.append(el("p", "muted", "Can't combine currencies: " + (conv.error || "exchange rates unavailable") +
      ". Each currency is shown on its own below; the base currency can be changed in Settings."));
    return { sec, data: null };
  }
  const rates = conv.rates || [];
  const note = el("p", "muted small report-rates",
    (rates.length ? `Converted at ${rateWhen}: ${ratesText(rates)} ` : "") +
    "The base currency can be changed in Settings.");
  return { sec, data: body.combined, note };
}

// The answer of a report (net, net worth): first and largest (issue #326).
function netLine(label: string, amount: string, currency: string) {
  const p = el("p", "report-lead");
  p.append(el("span", "report-lead-label muted", label));
  const value = el("span", "report-lead-value");
  value.append(el("strong", isNeg(amount) ? "neg-text" : isZero(amount) ? "" : "pos-text", signed(amount)));
  value.append(" ", el("span", "report-lead-cur muted", currency));
  p.append(" ", value);
  return p;
}

async function fetchReport<T>(url: string, myGen: number): Promise<T | null> {
  if (!currentReport(myGen)) return null;
  statusEl.textContent = "Loading…";
  bodyEl.replaceChildren();
  try {
    const res = await fetch(url);
    const body: Reply<T> = await res.json().catch(() => ({}));
    if (!currentReport(myGen)) return null;
    if (!res.ok) {
      statusEl.textContent = (body.fields && Object.values(body.fields).join("; ")) || body.error || `Error ${res.status}`;
      return null;
    }
    statusEl.textContent = "";
    return body;
  } catch (err) {
    if (currentReport(myGen)) statusEl.textContent = "Network error: " + errText(err);
    return null;
  }
}

// A range that ends before it starts: say so by the date fields and drop the
// report, which is of another range (issue #324).
function showRangeError(toInput: HTMLInputElement) {
  clearRangeError();
  gen++; // a report still loading is not of this range either
  statusEl.textContent = "";
  bodyEl.replaceChildren();
  rbExport.disabled = true;
  toInput.classList.add("invalid");
  toInput.setAttribute("aria-invalid", "true");
  const msg = el("p", "err range-error", "“To” must not be earlier than “From”.");
  msg.setAttribute("role", "alert");
  toInput.form?.append(msg);
}

// Whether the range of form "r", "rb" or "rm" is invalid; says so if it is.
function invalidRange(id: "r" | "rb" | "rm") {
  const from = $input(`#${id}-from`).value, to = $input(`#${id}-to`).value;
  if (!from || !to || from <= to) return false;
  showRangeError($input(`#${id}-to`));
  return true;
}

function clearRangeError() {
  document.querySelectorAll("#view-reports .range-error").forEach((e) => e.remove());
  document.querySelectorAll("#view-reports input.invalid").forEach((e) => {
    e.classList.remove("invalid");
    e.removeAttribute("aria-invalid");
  });
}

// ---- Income & expenses -----------------------------------------------------

// The range lives in the URL (?from=YYYY-MM-DD&to=YYYY-MM-DD, or ?all=1),
// so it survives reloads and can be bookmarked. No query = this month.
function presetRange(name: string | undefined): DateRange {
  const now = new Date();
  const y = now.getFullYear(), m = now.getMonth();
  switch (name) {
    case "this-month": return { from: ymd(new Date(y, m, 1)), to: ymd(new Date(y, m + 1, 0)) };
    case "last-month": return { from: ymd(new Date(y, m - 1, 1)), to: ymd(new Date(y, m, 0)) };
    case "this-year": return { from: ymd(new Date(y, 0, 1)), to: ymd(new Date(y, 11, 31)) };
    default: return { from: "", to: "" };
  }
}

function setRangeQuery(from: string, to: string, extra?: Record<string, string>) {
  clearRangeError();
  const q = new URLSearchParams(extra || {});
  if (from) q.set("from", from);
  if (to) q.set("to", to);
  if (!from && !to) q.set("all", "1");
  App.replaceQuery(q.toString());
}

// Marks the preset button (This month, …) that matches the form's dates.
function markPreset(id: string) {
  const from = $input(`#${id}-from`).value, to = $input(`#${id}-to`).value;
  document.querySelectorAll<HTMLElement>(`#${id}-filter-form [data-preset]`).forEach((b) => {
    const p = presetRange(b.dataset.preset);
    b.setAttribute("aria-pressed", String(p.from === from && p.to === to));
  });
}

// Dates apply as soon as they change, like on the transactions list; there
// is no Show button (issue #328).
for (const id of ["r-from", "r-to", "rb-from", "rb-to", "rm-from", "rm-to", "rbu-month"]) {
  const input = $input("#" + id);
  input.addEventListener("change", () => input.form?.requestSubmit());
  // With no submit button, Enter does nothing by itself in most of the forms.
  input.addEventListener("keydown", (ev) => {
    if (ev.key !== "Enter") return;
    ev.preventDefault();
    input.form?.requestSubmit();
  });
}

async function enterIncomeExpense(query: URLSearchParams) {
  let from = dateParam(query, "from");
  let to = dateParam(query, "to");
  if (!from && !to && query.get("all") !== "1") {
    ({ from, to } = presetRange("this-month"));
    setRangeQuery(from, to);
  }
  $input("#r-from").value = from;
  $input("#r-to").value = to;
  if (invalidRange("r")) return; // from the URL
  await loadIncomeExpense();
}

function rangeText(from: string, to: string) {
  if (from && to) return from === to ? fmtDay(from) : `${fmtDay(from)} to ${fmtDay(to)}`;
  if (from) return `since ${fmtDay(from)}`;
  if (to) return `until ${fmtDay(to)}`;
  return "all time";
}

async function loadIncomeExpense() {
  markPreset("r");
  const myGen = ++gen;
  const from = $input("#r-from").value, to = $input("#r-to").value;
  const params = new URLSearchParams();
  App.setDateRange(params, from, to); // whole days in this device's time zone
  await App.loadCurrencies(); // currency flags
  const body = await fetchReport<IncomeExpenseReport>("/api/reports/income-expense" + (params.toString() ? "?" + params : ""), myGen);
  if (!body) return;
  const list = body.currencies || [];
  if (!list.length) {
    statusEl.textContent = `No income or expenses (${rangeText(from, to)}).`;
    return;
  }
  // The filter shows the period; it is repeated only in print.
  const heading = el("p", "report-range muted print-only", `Period: ${rangeText(from, to)}`);
  bodyEl.append(heading);
  const comb = combinedSection(body, "the exchange rate of each day");
  if (comb) {
    if (comb.data) {
      fillFlow(comb.sec, comb.data);
      comb.sec.append(comb.note);
    }
    bodyEl.append(comb.sec);
  }
  for (const c of list) {
    bodyEl.append(currencyDetail(c.currency, !!comb?.data, [
      ["Income", fmtNeg(c.income)], ["Expenses", fmtNeg(c.expense)], ["Net", signed(c.net), netCls(c.net)],
    ], (sec) => fillFlow(sec, c)));
  }
}

// fillFlow draws one currency's income & expenses (or the combined one) into sec.
function fillFlow(sec: HTMLElement, c: ReportCurrencyFlow) {
  const count = (n: number, what: string) => `${n} ${what}${n === 1 ? "" : "s"}`;
  sec.append(netLine("Net (income − expenses)", c.net, c.currency));
  sec.append(barChart([
    { label: "Income", amount: c.income, cls: "bar-income", note: count(c.income_count, "transaction") },
    { label: "Expenses", amount: c.expense, cls: "bar-expense", note: count(c.expense_count, "transaction") },
  ], { label: `Income and expenses in ${c.currency}` }));

  const cols = el("div", "report-cols");
  for (const [title, items, total, cls] of [
    ["Expenses by category", c.expense_by_category, c.expense, "bar-expense"],
    ["Income by category", c.income_by_category, c.income, "bar-income"],
  ] as const) {
    if (!items || !items.length) continue; // the bars above already say 0
    const col = el("div", "report-col");
    col.append(el("h4", "", title));
    const t = num(total);
    col.append(barChart(items.map((it) => ({
      label: it.category_name || (it.category_uid ? "(unknown category)" : "(no category)"),
      amount: it.amount,
      cls,
      note: (t > 0 ? `${Math.round((num(it.amount) / t) * 1000) / 10}% · ` : "") + count(it.count, "transaction"),
    })), { label: `${title} in ${c.currency}` }));
    cols.append(col);
  }
  sec.append(cols);
}

$form("#r-filter-form").addEventListener("submit", (ev) => {
  ev.preventDefault();
  const from = $input("#r-from").value, to = $input("#r-to").value;
  if (invalidRange("r")) return;
  setRangeQuery(from, to);
  loadIncomeExpense();
});

document.querySelectorAll<HTMLElement>("#r-filter-form [data-preset]").forEach((b) => {
  b.addEventListener("click", () => {
    const { from, to } = presetRange(b.dataset.preset);
    $input("#r-from").value = from;
    $input("#r-to").value = to;
    setRangeQuery(from, to);
    loadIncomeExpense();
  });
});

// ---- Assets & liabilities --------------------------------------------------

async function enterAssetsLiabilities() {
  const myGen = ++gen;
  await App.loadCurrencies();
  const body = await fetchReport<AssetsLiabilitiesReport>("/api/reports/assets-liabilities", myGen);
  if (!body) return;
  const list = body.currencies || [];
  if (!list.length) {
    statusEl.textContent = "No balances yet.";
    return;
  }
  const comb = combinedSection(body, "the latest exchange rates");
  if (comb) {
    if (comb.data) {
      fillPosition(comb.sec, comb.data);
      comb.sec.append(comb.note);
    }
    bodyEl.append(comb.sec);
  }
  for (const c of list) {
    bodyEl.append(currencyDetail(c.currency, !!comb?.data, [
      ["Assets", fmtNeg(c.assets)], ["Liabilities", fmtNeg(c.liabilities)], ["Net worth", signed(c.net), netCls(c.net)],
    ], (sec) => fillPosition(sec, c)));
  }
}

// fillPosition draws one currency's assets & liabilities (or the combined one) into sec.
function fillPosition(sec: HTMLElement, c: ReportCurrencyPosition) {
  sec.append(netLine("Net worth (assets − liabilities)", c.net, c.currency));
  sec.append(barChart([
    { label: "Assets", amount: c.assets, cls: "bar-asset" },
    { label: "Liabilities", amount: c.liabilities, cls: "bar-liability" },
  ], { label: `Assets and liabilities in ${c.currency}` }));
  sec.append(el("h4", "", "By account"));
  sec.append(barChart((c.accounts || []).map((a) => ({
    label: a.name,
    sub: TYPE_LABEL[a.type] || a.type,
    amount: a.amount,
    cls: a.kind === "liability" ? "bar-liability" : "bar-asset",
    note: [
      a.original_currency && a.original_amount ? `${fmtNeg(a.original_amount)} ${a.original_currency}` : "",
      a.kind === "liability" ? (isNeg(a.amount) ? "in credit" : "debt") : (isNeg(a.amount) ? "overdrawn" : ""),
    ].filter(Boolean).join(" · "),
  })), { label: `Balances by account in ${c.currency}` }));
}

// ---- Balance transactions (issue #160) ---------------------------------------

// ?balance=<uid>[,<uid>…]&from=YYYY-MM-DD&to=YYYY-MM-DD (or &all=1), like
// income & expenses; no range = this month. The balances are picked with
// multiselect.ts (searchable, Select all). One balance: its statement.
// Several: a summary table with a row per balance, then each statement.
// Export PDF prints the statements (the print stylesheet keeps only the
// report, each statement on its own page) so the browser saves them as PDF.

const rbSel = $select("#rb-balance");
const rbExport = $button("#rb-export");
let rbReports: BalanceTransactionsReport[] | null = null; // last loaded reports, for the PDF file name
let rbRange: DateRange = { from: "", to: "" }; // of rbReports
const rbOpen = new Set<string>(); // balances whose transactions were opened; kept while the filters change

Multiselect.enhance(rbSel, { noun: "balance", nouns: "balances" });

function balancePlaceholder(sel: HTMLSelectElement, text: string) {
  sel.replaceChildren(new Option(text, ""));
  sel._msel?.sync();
}

// Offers list in sel (empty: the text when there are none) and selects the
// uids in keep. Returns how many of those are not offered (hidden or gone).
function setBalanceOptions(sel: HTMLSelectElement, list: Balance[], keep: string[], empty: string): number {
  const want = new Set(keep);
  sel._balances = list;
  if (list.length) sel.replaceChildren();
  else balancePlaceholder(sel, empty);
  for (const [type, heading] of Object.entries(TYPE_GROUP)) {
    const items = list.filter((b) => b.type === type);
    if (!items.length) continue;
    const g = document.createElement("optgroup");
    g.label = heading;
    for (const b of items) {
      const o = Object.assign(document.createElement("option"), {
        value: b.uid, textContent: `${b.name} (${b.currency})${b.hidden ? " · hidden" : ""}`,
      });
      o.dataset.short = b.name; // multiselect.ts summary
      g.append(o);
    }
    sel.append(g);
  }
  for (const o of sel.options) o.selected = want.has(o.value);
  sel._msel?.sync();
  return [...want].filter((uid) => !list.some((b) => b.uid === uid)).length;
}

async function enterBalanceReport(id: "rb" | "rm", query: URLSearchParams) {
  const sel = id === "rb" ? rbSel : rmSel;
  const updateQuery = id === "rb" ? rbQuery : rmQuery;
  const keep = (query.get("balance") || "").split(",").map((s) => s.trim()).filter(Boolean);

  // The router reuses the form. Remove the previous selection immediately,
  // even if the new list takes a while or never arrives.
  const myGen = ++gen;
  sel._balances = [];
  balancePlaceholder(sel, "Loading balances…");
  sel._msel?.close(false);
  statusEl.textContent = "Loading balances…";
  let list: Balance[] | undefined;
  try {
    const res = await fetch("/api/balances");
    if (res.ok) {
      const body: BalanceList = await res.json();
      list = (body.balances || []).filter((b) => !b.hidden);
    }
  } catch (_) { /* show the load error below */ }
  if (!currentReport(myGen)) return;
  if (!list) {
    balancePlaceholder(sel, "Balances unavailable");
    statusEl.textContent = "Could not load balances. Reload the page to try again.";
    return; // preserve the requested IDs for a retry
  }
  const dropped = setBalanceOptions(sel, list, keep, "No visible balances");
  if (!list.length) {
    updateQuery();
    statusEl.textContent = "No visible balances. Add a balance or unhide one under Balances.";
    noteDropped(dropped);
    return;
  }
  if (!sel.selectedOptions.length) { // none left, or none given
    sel.options[0].selected = true;
    sel._msel?.sync();
  }
  updateQuery();
  if (invalidRange(id)) {
    noteDropped(dropped);
    return;
  }
  const loading = id === "rb" ? loadBalanceTransactions() : loadBalanceMovement();
  const reportGen = gen;
  await loading;
  // Also when the report failed to load: the URL no longer names them.
  if (currentReport(reportGen)) noteDropped(dropped);
}

async function enterBalanceTransactions(query: URLSearchParams) {
  rbOpen.clear();
  let from = dateParam(query, "from");
  let to = dateParam(query, "to");
  if (!from && !to && query.get("all") !== "1") ({ from, to } = presetRange("this-month"));
  $input("#rb-from").value = from;
  $input("#rb-to").value = to;
  return enterBalanceReport("rb", query);
}

// A link may name balances that are hidden (or deleted) since: say that n
// were left out instead of silently showing others. how: what to do about it.
function noteDropped(n: number, noun = "balance", how?: string) {
  if (!n) return;
  const one = n === 1;
  bodyEl.prepend(el("p", "muted small",
    `${one ? (noun === "asset" ? "An " : "A ") + noun : `${n} ${noun}s`} in the link ${one ? "is" : "are"} hidden or no longer ${one ? "exists" : "exist"}, so ${one ? "it is" : "they are"} not shown. ` +
    (how ?? `Unhide ${one ? "it" : "them"} under Balances to report on ${one ? "it" : "them"}.`)));
}

const rbUIDs = () => [...rbSel.selectedOptions].map((o) => o.value).filter(Boolean);

function rbQuery() {
  const uids = rbUIDs();
  setRangeQuery($input("#rb-from").value, $input("#rb-to").value, uids.length ? { balance: uids.join(",") } : undefined);
}

function statementURL(uid: string, from: string, to: string) {
  const params = new URLSearchParams({ balance_uid: uid });
  App.setDateRange(params, from, to); // whole days in this device's time zone
  return "/api/reports/balance-transactions?" + params;
}

async function loadBalanceTransactions() {
  markPreset("rb");
  const myGen = ++gen;
  rbReports = null;
  rbExport.disabled = true;
  const uids = rbUIDs();
  if (!uids.length) {
    bodyEl.replaceChildren();
    statusEl.textContent = "Choose at least one balance.";
    return;
  }
  const from = $input("#rb-from").value, to = $input("#rb-to").value;
  await App.loadCurrencies();
  if (!currentReport(myGen)) return;
  if (uids.length === 1) {
    const body = await fetchReport<BalanceTransactionsReport>(statementURL(uids[0], from, to), myGen);
    if (!body) return;
    rbReports = [body];
    rbRange = { from, to };
    rbExport.disabled = false;
    bodyEl.append(statement(body, from, to));
    bodyEl.append(el("p", "muted small report-printed", `Generated ${shownDate(new Date())}`));
    return;
  }

  statusEl.textContent = "Loading…";
  bodyEl.replaceChildren();
  const results = await mapLimit(uids, FETCH_AT_ONCE, (uid) => getReport<BalanceTransactionsReport>(statementURL(uid, from, to)));
  if (!currentReport(myGen)) return;
  const bad = results.findIndex((r) => r.error);
  if (bad >= 0) {
    const name = ((rbSel._balances || []).find((b) => b.uid === uids[bad]) || { name: uids[bad] }).name;
    statusEl.textContent = `${name}: ${results[bad].error}`;
    return;
  }
  statusEl.textContent = "";
  const bodies = results.flatMap((r) => (r.body ? [r.body] : []));
  rbReports = bodies;
  rbRange = { from, to };
  rbExport.disabled = false;

  // Overview: a row per balance, each in its own currency (never added up).
  const head = el("div", "report-statement-head");
  head.append(el("h3", "report-cur", `${bodies.length} balances`));
  head.append(el("p", "report-range muted print-only", `Period: ${rangeText(from, to)}`));
  bodyEl.append(head);
  const wrap = el("div", "table-wrap");
  const table = el("table", "statement statement-overview stack-table");
  const thead = el("thead");
  const hr = el("tr");
  for (const [t, cls] of [["Balance", ""], ["Currency", ""], ["Opening", "num"], ["In", "num"], ["Out", "num"], ["Closing", "num"], ["Transactions", "num"]]) {
    hr.append(el("th", cls, t));
  }
  thead.append(hr);
  const tbody = el("tbody");
  for (const body of bodies) {
    const b = body.balance;
    const tr = el("tr");
    tr.append(el("td", "", `${b.name}${b.kind === "liability" ? " (debt)" : ""}`));
    tr.append(el("td", "", b.currency));
    tr.append(el("td", "num", fmtNeg(body.opening_amount)));
    tr.append(el("td", "num pos-text", fmtAmount(body.money_in)));
    tr.append(el("td", "num neg-text", fmtAmount(body.money_out)));
    tr.append(el("td", "num", fmtNeg(body.closing_amount)));
    tr.append(el("td", "num", String(body.count)));
    tbody.append(tr);
  }
  table.append(thead, tbody);
  App.labelCells(table);
  wrap.append(table);
  bodyEl.append(wrap);
  for (const body of bodies) bodyEl.append(statement(body, from, to));
  bodyEl.append(el("p", "muted small report-printed", `Generated ${shownDate(new Date())}`));
}

// One balance's statement: heading, summary and table of transactions, which
// is closed until asked for (issue #508).
function statement(body: BalanceTransactionsReport, from: string, to: string) {
  const sec = el("section", "report-statement");
  const b = body.balance;
  const liability = b.kind === "liability";
  const what = liability ? "Debt" : "Balance";
  const head = el("div", "report-statement-head");
  head.append(el("h3", "report-cur", `${b.name} · ${App.currencyText(b.currency)}`));
  const about = el("p", "report-range muted", TYPE_LABEL[b.type] || b.type);
  about.append(el("span", "print-only", ` · Period: ${rangeText(from, to)}`));
  head.append(about);
  sec.append(head);

  const summary = el("dl", "report-summary");
  const item = (label: string, value: string, cls?: string) => {
    const d = el("div", "");
    d.append(el("dt", "muted", label), el("dd", cls || "", value));
    summary.append(d);
  };
  item(`Opening ${what.toLowerCase()}`, fmtNeg(body.opening_amount));
  item(liability ? "In (payments)" : "Money in", fmtAmount(body.money_in), "pos-text");
  item(liability ? "Out (charges)" : "Money out", fmtAmount(body.money_out), "neg-text");
  item(`Closing ${what.toLowerCase()}`, fmtNeg(body.closing_amount));
  item("Transactions", String(body.count));
  sec.append(summary);

  const list = body.transactions || [];
  if (!list.length) {
    sec.append(el("p", "group-empty", "No transactions in this period."));
    return sec;
  }
  const { det: view, table } = tableView("Show transactions", "statement-transactions");
  view.open = rbOpen.has(b.uid);
  view.addEventListener("toggle", () => {
    if (view.open) rbOpen.add(b.uid);
    else rbOpen.delete(b.uid);
  });
  const thead = el("thead");
  const hr = el("tr");
  for (const [t, cls] of [["Date", ""], ["Type", ""], ["Details", ""], ["In", "num"], ["Out", "num"], [what, "num"]]) {
    hr.append(el("th", cls, t));
  }
  thead.append(hr);
  const tbody = el("tbody");
  for (const e of list) {
    const tr = el("tr");
    tr.append(el("td", "time", shownDate(e.spent_at)));
    tr.append(el("td", "type", TX_TYPE_LABEL[e.type] || e.type));
    const det = el("td", "details");
    const parts: string[] = [];
    if (e.category_name || e.category_uid) parts.push(e.category_name || "(unknown category)");
    if (e.counterparty) parts.push((e.money_in ? "from " : "to ") + e.counterparty);
    if (parts.length) det.append(el("span", "", parts.join(" · ")));
    if (e.currency !== b.currency) det.append(el("span", "muted foreign-amt", `${fmtAmount(e.amount)} ${e.currency}`));
    if (e.note) det.append(el("span", "muted note-line", e.note));
    tr.append(det);
    tr.append(el("td", "num pos-text", e.money_in ? fmtAmount(e.money_in) : ""));
    tr.append(el("td", "num neg-text", e.money_out ? fmtAmount(e.money_out) : ""));
    tr.append(el("td", "num", fmtNeg(e.amount_after)));
    tbody.append(tr);
  }
  const tfoot = el("tfoot");
  const fr = el("tr");
  fr.append(el("th", "", "Total"), el("th", ""), el("th", ""));
  fr.append(el("th", "num", fmtAmount(body.money_in)), el("th", "num", fmtAmount(body.money_out)), el("th", "num", fmtNeg(body.closing_amount)));
  tfoot.append(fr);
  table.append(thead, tbody, tfoot);
  App.labelCells(table);
  sec.append(view);
  return sec;
}

// "−1,234.50" for a negative decimal string, else fmtAmount.
function fmtNeg(s: string) { return isNeg(s) ? "−" + fmtAmount(String(s).slice(1)) : fmtAmount(s); }

// "DD MMM YYYY HH:mm" (12-hour on a 12-hour device) in the device's time zone (the raw value if unparsable).
const shownDate = (v: string | Date) => App.fmtDateTime(v);

$form("#rb-filter-form").addEventListener("submit", (ev) => {
  ev.preventDefault();
  if (!rbSel._balances?.length || invalidRange("rb")) return;
  rbQuery();
  loadBalanceTransactions();
});
rbSel.addEventListener("change", () => rbSel.form?.requestSubmit());

document.querySelectorAll<HTMLElement>("#rb-filter-form [data-preset]").forEach((btn) => {
  btn.addEventListener("click", () => {
    if (!rbSel._balances?.length) return;
    const { from, to } = presetRange(btn.dataset.preset);
    $input("#rb-from").value = from;
    $input("#rb-to").value = to;
    rbQuery();
    loadBalanceTransactions();
  });
});

// Export PDF: the browser's print dialog ("Save as PDF"); style.css's
// print rules keep only the report. The document title is the suggested
// file name while printing. A real PDF is made by the browser, so names and
// notes in any script (e.g. Thai) come out right with no server-side fonts.
rbExport.addEventListener("click", () => {
  if (!rbReports) return;
  const { from, to } = rbRange;
  const who = rbReports.length === 1 ? rbReports[0].balance.name : `${rbReports.length} balances`;
  const name = `${who} transactions ${from || "start"} to ${to || ymd(new Date())}`
    .replace(/[\\/:*?"<>|]+/g, "-");
  const saved = document.title;
  document.title = name;
  const restore = () => {
    document.title = saved;
    window.removeEventListener("afterprint", restore);
  };
  window.addEventListener("afterprint", restore);
  window.print();
});

// A printed statement always lists its transactions: open the closed tables
// for the print (Export PDF or the browser's own command), then close them.
let openedForPrint: HTMLDetailsElement[] = [];
window.addEventListener("beforeprint", () => {
  const closed = bodyEl.querySelectorAll<HTMLDetailsElement>("details.statement-transactions:not([open])");
  openedForPrint.push(...closed);
  for (const d of closed) d.open = true;
});
window.addEventListener("afterprint", () => {
  for (const d of openedForPrint) d.open = false;
  openedForPrint = [];
});

// ---- Balance movement (issue #246) -------------------------------------------

// ?balance=<uid>[,<uid>…]&from=YYYY-MM-DD&to=YYYY-MM-DD (or &all=1)&interval=day|week|month,
// like balance transactions; no range = this month, no interval = auto.
// One balance: its summary, a line chart and a table of the points. Several
// (picked with multiselect.ts): one section with a summary row, a line and a
// table column per balance. Amounts are in the base currency (issue #381);
// without an exchange rate they stay in their own, with a section per
// currency, since those can't share an axis. Charts are SVG built with the DOM (so the
// CSP needs no inline styles) with a crosshair and tooltip.

const rmSel = $select("#rm-balance");
const rmInterval = $select("#rm-interval");
const INTERVALS = ["auto", "day", "week", "month"];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const SERIES_SLOTS = 8; // categorical colors .lc-s1 … .lc-s8 (style.css); past that, dashed lines
const FETCH_AT_ONCE = 6;
// The loaded report's charts, redrawn on resize.
let rmCharts: { box: HTMLElement; spec: ChartSpec; width: number }[] = [];
let rmObserver: ResizeObserver | null = null;

Multiselect.enhance(rmSel, { noun: "balance", nouns: "balances" });

async function enterBalanceMovement(query: URLSearchParams) {
  let from = dateParam(query, "from");
  let to = dateParam(query, "to");
  if (!from && !to && query.get("all") !== "1") ({ from, to } = presetRange("this-month"));
  $input("#rm-from").value = from;
  $input("#rm-to").value = to;
  const interval = query.get("interval") ?? "";
  rmInterval.value = INTERVALS.includes(interval) ? interval : "auto";
  return enterBalanceReport("rm", query);
}

const rmUIDs = () => [...rmSel.selectedOptions].map((o) => o.value).filter(Boolean);
const balanceName = (uid: string) => ((rmSel._balances || []).find((b) => b.uid === uid) || { name: uid }).name;

function rmQuery() {
  const extra: Record<string, string> = {};
  const uids = rmUIDs();
  if (uids.length) extra.balance = uids.join(",");
  if (rmInterval.value !== "auto") extra.interval = rmInterval.value;
  setRangeQuery($input("#rm-from").value, $input("#rm-to").value, extra);
}


// The label of one point: its day, week or month.
function periodText(p: Period, interval: Interval) {
  if (interval === "day" || p.date === p.end_date) return fmtDay(p.date);
  if (interval === "month" && p.date.endsWith("-01")) {
    const [y, m] = p.date.split("-").map(Number);
    const last = new Date(y, m, 0).getDate();
    if (Number(p.end_date.slice(8)) === last) return `${MONTHS[m - 1]} ${y}`;
  }
  const sameYear = p.date.slice(0, 4) === p.end_date.slice(0, 4);
  return `${fmtDay(p.date, !sameYear)} – ${fmtDay(p.end_date)}`;
}

function movementURL(uid: string, from: string, to: string, interval: string) {
  // Always with the projection: the server leaves it out of a range that ends before today.
  const params = new URLSearchParams({ balance_uid: uid, interval, tz: deviceTZ(), projected: "true" });
  App.setDateRange(params, from, to); // whole days in this device's time zone
  return "/api/reports/balance-movement?" + params;
}

// GET a report without touching the page: {body} or {error}.
async function getReport<T>(url: string): Promise<Loaded<T>> {
  try {
    const res = await fetch(url);
    const body: T & Partial<ApiError> = await res.json().catch(() => ({}));
    if (!res.ok) return { error: (body.fields && Object.values(body.fields).join("; ")) || body.error || `Error ${res.status}` };
    return { body };
  } catch (err) {
    return { error: "Network error: " + errText(err) };
  }
}

// fn over items, at most n at a time; the results in the items' order.
async function mapLimit<T, R>(items: T[], n: number, fn: (item: T, i: number) => Promise<R>): Promise<R[]> {
  const out = new Array<R>(items.length);
  let next = 0;
  const worker = async () => {
    while (next < items.length) {
      const i = next++;
      out[i] = await fn(items[i], i);
    }
  };
  await Promise.all(Array.from({ length: Math.min(n, items.length) }, worker));
  return out;
}

async function loadBalanceMovement() {
  markPreset("rm");
  const myGen = ++gen;
  rmCharts = [];
  if (rmObserver) rmObserver.disconnect();
  const uids = rmUIDs();
  if (!uids.length) {
    bodyEl.replaceChildren();
    statusEl.textContent = "Choose at least one balance.";
    return;
  }
  const from = $input("#rm-from").value, to = $input("#rm-to").value;
  await App.loadCurrencies();
  if (!currentReport(myGen)) return;
  if (uids.length === 1) {
    const body = await fetchReport<BalanceMovementReport>(movementURL(uids[0], from, to, rmInterval.value), myGen);
    if (body) showOneMovement(...inBase([body]), from, to);
    return;
  }

  statusEl.textContent = "Loading…";
  bodyEl.replaceChildren();
  const failed = (results: Loaded<unknown>[], at: (i: number) => number) => {
    const i = results.findIndex((r) => r.error);
    if (i < 0) return false;
    statusEl.textContent = `${balanceName(uids[at(i)])}: ${results[i].error}`;
    return true;
  };
  const results = await mapLimit(uids, FETCH_AT_ONCE, (uid) => getReport<BalanceMovementReport>(movementURL(uid, from, to, rmInterval.value)));
  if (!currentReport(myGen) || failed(results, (i) => i)) return;
  const bodies = results.flatMap((r) => (r.body ? [r.body] : []));

  // With no "From" each balance starts at its own first transaction (and
  // "Auto" picks an interval for that span): load the others again from the
  // earliest start at its interval, so that the points line up.
  const startOf = (b: BalanceMovementReport) => b.points?.[0]?.date || "";
  const lead = bodies.filter(startOf).reduce<BalanceMovementReport | null>((a, b) => (!a || startOf(b) < startOf(a) ? b : a), null);
  if (lead) {
    const redo: number[] = [];
    bodies.forEach((b, i) => { if (startOf(b) !== startOf(lead) || b.interval !== lead.interval) redo.push(i); });
    if (redo.length) {
      statusEl.textContent = "Loading…";
      const again = await mapLimit(redo, FETCH_AT_ONCE, (i) => getReport<BalanceMovementReport>(movementURL(uids[i], startOf(lead), to, lead.interval)));
      if (!currentReport(myGen) || failed(again, (k) => redo[k])) return;
      redo.forEach((i, k) => { bodies[i] = again[k].body ?? bodies[i]; });
    }
  }
  statusEl.textContent = "";
  showManyMovements(bodies, from, to);
}

// The movements in the base currency and the note on the rates used; or, when
// a rate is missing, unchanged and the note says why.
function inBase(bodies: BalanceMovementReport[]): [MovementView[], HTMLElement | null] {
  const target = bodies[0].conversion.currency;
  if (bodies.every((b) => b.balance.currency === target)) return [bodies, null];
  const missing = [...new Set(bodies.filter((b) => !b.converted).map((b) => b.balance.currency))].sort();
  if (missing.length) {
    return [bodies, el("p", "muted report-rates", `Can't show amounts in ${target}: no exchange rate for ${missing.join(", ")}. ` +
      "Amounts are in each balance's own currency; the base currency can be changed in Settings.")];
  }
  const views = bodies.map((b): MovementView => {
    if (!b.converted || b.balance.currency === target) return b;
    const { currency, ...amounts } = b.converted;
    const projection = b.projection?.converted ? { ...b.projection, ...b.projection.converted } : null;
    return { ...b, ...amounts, projection, balance: { ...b.balance, currency }, original: b };
  });
  const rates = new Map(bodies.flatMap((b) => b.conversion.rates).map((r) => [`${r.from} ${r.rate} ${r.date}`, r]));
  return [views, el("p", "muted small report-rates",
    `Every amount is converted at the latest exchange rate, whatever its date: ${ratesText([...rates.values()])} ` +
    "The base currency can be changed in Settings.")];
}

// A converted amount's own, under it: "30.00 EUR".
function ownAmount(view: MovementView, amount: (b: BalanceMovementReport) => string) {
  return view.original ? [el("span", "muted note-line own-amount", `${fmtNeg(amount(view.original))} ${view.original.balance.currency}`)] : [];
}

// The projected points of body, matched with periods by date. None when no
// planned transaction changes them, so that such a balance looks as recorded.
function projectedPoints(body: BalanceMovementReport, periods: Period[]) {
  if (!body.projection?.count) return [];
  const byDate = new Map(body.projection.points.map((p) => [p.date, p]));
  return periods.map((p) => byDate.get(p.date) || null);
}

// Where the planned transactions take a balance, in words: the lowest amount
// of an asset, the highest debt of a liability.
function projectionText(body: BalanceMovementReport) {
  if (!body.projection?.count) return [];
  const { count, low, high } = body.projection, b = body.balance;
  const liability = b.kind === "liability", worst = liability ? high : low;
  return [el("p", "report-projection", `${b.name}: with ${count} planned transaction${count === 1 ? "" : "s"}, ` +
    `the ${liability ? "highest projected debt" : "lowest projected balance"} is ${fmtNeg(worst.amount)} ${b.currency} on ${fmtDay(worst.date)}` +
    `${!liability && isNeg(worst.amount) ? ", below zero" : ""}.`)];
}

// The key of the two kinds of line.
function projectionKey() {
  return [["Recorded", ""], ["Projected", " lc-projected"]].map(([name, cls]) => {
    const key = el("span", "lc-key");
    key.append(swatch("lc-any" + cls), el("span", "", name));
    return key;
  });
}

function legendOf(keys: HTMLElement[]) {
  const legend = el("div", "lc-legend");
  legend.setAttribute("aria-hidden", "true"); // the text and the tables name every line
  legend.append(...keys);
  return legend;
}

function summaryList() {
  const summary = el("dl", "report-summary");
  const item = (label: string, value: string, cls?: string, more: HTMLElement[] = []) => {
    const d = el("div", "");
    const dd = el("dd", cls || "", value);
    dd.append(...more);
    d.append(el("dt", "muted", label), dd);
    summary.append(d);
  };
  return { summary, item };
}

const changeText = (body: BalanceMovementReport) => (body.balance.kind === "liability" ? signed(negate(body.net)) : signed(body.net));
const changeCls = (body: BalanceMovementReport) => (isZero(body.net) ? "" : isNeg(body.net) ? "neg-text" : "pos-text");
const intervalCount = (n: number, interval: Interval) => `${n} ${interval}${n === 1 ? "" : "s"}`;
const spanText = (points: Period[], from: string, to: string) => (points.length ? `${fmtDay(points[0].date)} to ${fmtDay(points[points.length - 1].end_date)}` : rangeText(from, to));

function showOneMovement([body]: MovementView[], note: HTMLElement | null, from: string, to: string) {
  const b = body.balance;
  const liability = b.kind === "liability";
  const what = liability ? "Debt" : "Balance";
  const periods = body.points || [];
  const points = knownPoints(periods), projected = projectedPoints(body, periods);
  const head = el("div", "report-statement-head");
  head.append(el("h3", "report-cur", `${b.name} · ${App.currencyText(b.currency)}`));
  head.append(el("p", "report-range muted",
    `${TYPE_LABEL[b.type] || b.type}${body.original ? ` in ${body.original.balance.currency}` : ""} · Period: ${spanText(periods, from, to)} · ` +
    intervalCount(periods.length, body.interval)));
  bodyEl.append(head);

  const { summary, item } = summaryList();
  item(`Opening ${what.toLowerCase()}`, fmtNeg(body.opening_amount), "", ownAmount(body, (o) => o.opening_amount));
  item(`Closing ${what.toLowerCase()}`, fmtNeg(body.closing_amount), "", ownAmount(body, (o) => o.closing_amount));
  item("Change", changeText(body), changeCls(body));
  item("Lowest", `${fmtNeg(body.low.amount)} (${fmtDay(body.low.date)})`);
  item("Highest", `${fmtNeg(body.high.amount)} (${fmtDay(body.high.date)})`);
  item("Transactions", String(body.count));
  bodyEl.append(summary, ...projectionText(body));

  if (!points.length && !projected.length) {
    bodyEl.append(el("p", "group-empty", NOTHING_KNOWN));
    if (note) bodyEl.append(note);
    return;
  }
  if (projected.length) bodyEl.append(legendOf(projectionKey()));
  const box = el("div", "line-chart");
  bodyEl.append(box);
  addChart(box, {
    interval: body.interval,
    periods,
    series: [{ name: b.name, currency: b.currency, liability, points, projected, cls: liability ? "lc-debt" : "", area: true }],
    label: [
      ...(points.length ? [`${what} of ${b.name} from ${fmtDay(points[0].date)} to ${fmtDay(points[points.length - 1].end_date)}: ` +
        `${body.opening_amount} to ${body.closing_amount} ${b.currency}`] : []),
      ...projectedLabel(b.name, projected, b.currency),
    ].join("; "),
  });

  // Table view of the same points (accessible, and exact amounts).
  const { det, table } = tableView();
  const thead = el("thead");
  const hr = el("tr");
  for (const [t, cls] of [[intervalTitle(body.interval), ""],
    ["In", "num"], ["Out", "num"], ["Transactions", "num"], [what, "num"], ...(projected.length ? [[`Projected ${what.toLowerCase()}`, "num"]] : [])]) {
    hr.append(el("th", cls, t));
  }
  thead.append(hr);
  const tbody = el("tbody");
  periods.slice(0, Math.max(points.length, projected.length)).forEach((period, i) => {
    const tr = el("tr"), p = points.at(i);
    tr.append(el("td", "time", periodText(period, body.interval)));
    tr.append(el("td", "num pos-text", !p || isZero(p.money_in) ? "" : fmtAmount(p.money_in)));
    tr.append(el("td", "num neg-text", !p || isZero(p.money_out) ? "" : fmtAmount(p.money_out)));
    tr.append(el("td", "num", p?.count ? String(p.count) : ""));
    tr.append(el("td", "num", p ? fmtNeg(p.amount) : ""));
    if (projected.length) tr.append(projectedCell(projected[i]));
    tbody.append(tr);
  });
  table.append(thead, tbody);
  App.labelCells(table);
  bodyEl.append(det);
  if (note) bodyEl.append(note);
}

const projectedCell = (p: ReportProjectedPoint | null) => el("td", "num", p ? fmtNeg(p.amount) : "");

// The projected end of a line, for a chart's label.
function projectedLabel(name: string, projected: (ReportProjectedPoint | null)[], currency: string) {
  const last = projected.at(-1);
  return last ? [`${name} projected to be ${last.amount} ${currency} on ${fmtDay(last.end_date)}`] : [];
}

const intervalTitle = (interval: Interval) => (interval === "day" ? "Day" : interval === "week" ? "Week" : "Month");

// A closed <details> holding an empty statement table.
function tableView(label = "Show as a table", cls = "movement-table") {
  const det = el("details", cls);
  det.append(el("summary", "", label));
  const wrap = el("div", "table-wrap");
  const table = el("table", "statement stack-table");
  wrap.append(table);
  det.append(wrap);
  return { det, table };
}

// A balance's color class: from its place among all the balances (not among
// the chosen ones), so a balance keeps its color when others are added or
// removed, and no two share one whatever their currencies. Past the eight colors, lines are dashed.
function seriesClass(b: ReportBalanceRef) {
  const i = Math.max(0, (rmSel._balances || []).findIndex((x) => x.uid === b.uid));
  const dash = Math.floor(i / SERIES_SLOTS) % 3;
  return `lc-s${(i % SERIES_SLOTS) + 1}${dash ? ` lc-dash${dash}` : ""}`;
}

function swatch(cls: string) {
  const s = el("span", "lc-swatch " + cls);
  s.setAttribute("aria-hidden", "true");
  return s;
}

function showManyMovements(bodies: BalanceMovementReport[], from: string, to: string) {
  // The points of all the balances line up (see loadBalanceMovement); the
  // longest list gives the periods, and points are matched by date.
  const periods = bodies.reduce<ReportMovementPoint[]>((a, b) => ((b.points || []).length > a.length ? b.points : a), []);
  const interval = bodies[0].interval;
  const head = el("div", "report-statement-head");
  head.append(el("p", "report-range muted",
    `${bodies.length} balances · Period: ${spanText(periods, from, to)} · ${intervalCount(periods.length, interval)}`));
  bodyEl.append(head);

  const [views, note] = inBase(bodies);
  const converted = views.some((v) => v.original);
  if (note && !converted) bodyEl.append(note); // says why there are several sections
  const groups = new Map<string, MovementView[]>();
  for (const body of views) {
    const c = body.balance.currency;
    const list = groups.get(c);
    if (list) list.push(body);
    else groups.set(c, [body]);
  }
  for (const [cur, list] of [...groups].sort(([a], [b]) => (a < b ? -1 : 1))) {
    const sec = currencySection(cur, converted ? "All currencies · in " : "");
    const series = list.map((body) => {
      const byDate = new Map((body.points || []).map((p) => [p.date, p]));
      return {
        body, name: body.balance.name, currency: cur, liability: body.balance.kind === "liability",
        points: knownPoints(periods.map((p) => byDate.get(p.date) || null)), projected: projectedPoints(body, periods), cls: seriesClass(body.balance),
      };
    });

    // Summary: a row per balance.
    const sumWrap = el("div", "table-wrap");
    const sum = el("table", "statement stack-table movement-summary");
    const sh = el("tr");
    for (const [t, cls] of [["Balance", ""], ["Opening", "num"], ["Closing", "num"], ["Change", "num"],
      ["Lowest", "num"], ["Highest", "num"], ["Transactions", "num"]]) sh.append(el("th", cls, t));
    const sthead = el("thead");
    sthead.append(sh);
    const sbody = el("tbody");
    for (const s of series) {
      const { body } = s, b = body.balance;
      const tr = el("tr");
      const name = el("td", "details");
      const line = el("span", "lc-name");
      line.append(swatch(s.cls), el("span", "", b.name));
      name.append(line);
      const sub = [(TYPE_LABEL[b.type] || b.type) + (body.original ? ` in ${body.original.balance.currency}` : "")];
      if (s.liability) sub.push("amounts are the debt");
      if (b.hidden) sub.push("hidden");
      name.append(el("span", "muted note-line", sub.join(" · ")));
      tr.append(name);
      for (const amount of [(m: BalanceMovementReport) => m.opening_amount, (m: BalanceMovementReport) => m.closing_amount]) {
        const td = el("td", "num"), both = el("div", "", fmtNeg(amount(body)));
        both.append(...ownAmount(body, amount));
        td.append(both);
        tr.append(td);
      }
      tr.append(el("td", "num " + changeCls(body), changeText(body)));
      tr.append(el("td", "num", `${fmtNeg(body.low.amount)} (${fmtDay(body.low.date, false)})`));
      tr.append(el("td", "num", `${fmtNeg(body.high.amount)} (${fmtDay(body.high.date, false)})`));
      tr.append(el("td", "num", String(body.count)));
      sbody.append(tr);
    }
    sum.append(sthead, sbody);
    App.labelCells(sum);
    sumWrap.append(sum);
    sec.append(sumWrap, ...series.flatMap((s) => projectionText(s.body)));

    const knownPeriods = Math.max(...series.map((s) => Math.max(s.points.length, s.projected.length)));
    if (!knownPeriods) {
      sec.append(el("p", "group-empty", NOTHING_KNOWN));
      bodyEl.append(sec);
      continue;
    }

    // Chart, with a legend when there is more than one line.
    const keys = series.length > 1 ? series.map((s) => {
      const key = el("span", "lc-key");
      key.append(swatch(s.cls), el("span", "", s.name));
      return key;
    }) : [];
    if (series.some((s) => s.projected.length)) keys.push(...projectionKey());
    if (keys.length) sec.append(legendOf(keys));
    const box = el("div", "line-chart");
    sec.append(box);
    addChart(box, {
      interval, periods, series,
      label: `${series.map((s) => s.name).join(", ")} in ${cur}` + (periods.length
        ? ` from ${fmtDay(periods[0].date)} to ${fmtDay(periods[periods.length - 1].end_date)}` : "") +
        series.flatMap((s) => projectedLabel(s.name, s.projected, cur)).map((t) => `; ${t}`).join(""),
    });

    // Table view: the amount of every balance at the end of each period.
    const { det, table } = tableView();
    const thead = el("thead");
    const hr = el("tr");
    hr.append(el("th", "", intervalTitle(interval)));
    for (const s of series) {
      hr.append(el("th", "num", s.name));
      if (s.projected.length) hr.append(el("th", "num", `${s.name} (projected)`));
    }
    thead.append(hr);
    const tbody = el("tbody");
    periods.slice(0, knownPeriods).forEach((p, i) => {
      const tr = el("tr");
      tr.append(el("td", "time", periodText(p, interval)));
      for (const s of series) {
        tr.append(el("td", "num", s.points[i] ? fmtNeg(s.points[i].amount) : ""));
        if (s.projected.length) tr.append(projectedCell(s.projected[i]));
      }
      tbody.append(tr);
    });
    table.append(thead, tbody);
    App.labelCells(table);
    sec.append(det);
    bodyEl.append(sec);
  }
  if (note && converted) bodyEl.append(note);
}

// The points up to today: nobody knows the balances of the days after it, so
// the line stops there (issue #319). Transactions dated in the future are
// real entries, so the line goes on to the last one of them.
function knownPoints<P extends ReportMovementPoint | null>(points: P[]): P[] {
  const today = ymd(new Date());
  let n = points.length;
  for (; n > 0; n--) {
    const p = points[n - 1];
    if (p && (p.date <= today || p.count > 0)) break;
  }
  return points.slice(0, n);
}

const NOTHING_KNOWN = "This range is after today, so there is nothing to draw yet.";

const negate = (s: string) => (isNeg(s) ? String(s).slice(1) : isZero(s) ? s : "-" + s);

// About n "nice" tick values (1, 2 or 5 × 10^k apart) covering [lo, hi].
function niceTicks(lo: number, hi: number, n: number) {
  if (lo === hi) {
    const pad = Math.abs(lo) / 10 || 1;
    lo -= pad;
    hi += pad;
  }
  const raw = (hi - lo) / n;
  const mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const step = [1, 2, 5, 10].map((m) => m * mag).find((s) => s >= raw) || 10 * mag;
  const start = Math.floor(lo / step) * step, end = Math.ceil(hi / step) * step;
  const ticks: number[] = [];
  for (let v = start; v <= end + step / 2; v += step) ticks.push(Math.round(v / step) * step);
  return { ticks, min: start, max: end, step };
}

// Compact axis labels: 1,250 · 12.5K · 3.2M.
function axisText(v: number, step: number) {
  const a = Math.abs(v);
  const fmt = (x: number, d: number) => new Intl.NumberFormat(undefined, { maximumFractionDigits: d }).format(x);
  const sign = v < 0 ? "−" : "";
  if (a >= 1e9) return sign + fmt(a / 1e9, step < 1e9 ? 2 : 0) + "B";
  if (a >= 1e6) return sign + fmt(a / 1e6, step < 1e6 ? 2 : 0) + "M";
  if (a >= 1e4) return sign + fmt(a / 1e3, step < 1e3 ? 1 : 0) + "K";
  return sign + fmt(a, step < 1 ? 2 : 0);
}

function svgEl<K extends keyof SVGElementTagNameMap>(tag: K, attrs: Record<string, string | number>, text?: string): SVGElementTagNameMap[K] {
  const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  if (text !== undefined) e.textContent = text;
  return e;
}

// Draws spec into box now and again when the box changes width.
function addChart(box: HTMLElement, spec: ChartSpec) {
  rmCharts.push({ box, spec, width: 0 });
  drawChart(box, spec);
  if (!window.ResizeObserver) return;
  if (!rmObserver) {
    rmObserver = new ResizeObserver((entries, observer) => {
      for (const ent of entries) {
        const c = rmCharts.find((x) => x.box === ent.target);
        if (!c || !c.box.isConnected) { observer.unobserve(ent.target); continue; }
        if (Math.abs(c.box.clientWidth - c.width) < 4) continue;
        drawChart(c.box, c.spec);
      }
    });
  }
  rmObserver.observe(box);
}

// A line chart of spec. A point's amount is the balance (the debt of a
// liability) at the end of its period.
function drawChart(box: HTMLElement, spec: ChartSpec) {
  const { interval, periods, series } = spec;
  const c = rmCharts.find((x) => x.box === box);
  if (c) c.width = box.clientWidth;
  box.replaceChildren();
  const n = periods.length;
  const many = series.length > 1;
  const W = Math.max(280, box.clientWidth || 640), H = W < 500 ? 220 : 280;
  // Up to four lines are also named at their right end.
  const endLabels = many && series.length <= 4;
  const M = { top: 12, right: endLabels ? Math.min(120, Math.round(W * 0.24)) : 16, bottom: 28, left: 58 };
  const iw = W - M.left - M.right, ih = H - M.top - M.bottom;
  const vals = series.map((s) => s.points.map((p) => (p ? Number(p.amount) || 0 : null)));
  const plans = series.map((s) => s.projected.map((p) => (p ? Number(p.amount) || 0 : null)));
  const all = [...vals, ...plans].flat().filter((v): v is number => v !== null);
  let lo = all.length ? Math.min(...all) : 0, hi = all.length ? Math.max(...all) : 0;
  if (lo > 0 && lo > hi * 0.5) { /* keep the line readable: don't force 0 in */ } else { lo = Math.min(lo, 0); hi = Math.max(hi, 0); }
  const yt = niceTicks(lo, hi, W < 500 ? 4 : 5);
  const x = (i: number) => M.left + (n === 1 ? iw / 2 : (i / (n - 1)) * iw);
  const y = (v: number) => M.top + ih - ((v - yt.min) / (yt.max - yt.min || 1)) * ih;

  const svg = svgEl("svg", { width: W, height: H, viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": spec.label });

  // Grid and y axis.
  for (const v of yt.ticks) {
    svg.append(svgEl("line", { x1: M.left, x2: W - M.right, y1: y(v), y2: y(v), class: v === 0 ? "lc-zero" : "lc-grid" }));
    svg.append(svgEl("text", { x: M.left - 8, y: y(v), class: "lc-axis", "text-anchor": "end", "dominant-baseline": "middle" }, axisText(v, yt.step)));
  }
  // X labels: up to ~W/90 of them, evenly spread, never overlapping.
  const maxLabels = Math.max(2, Math.floor(iw / 72));
  const every = Math.max(1, Math.ceil(n / maxLabels));
  const label = (p: Period) => interval === "month" ? `${MONTHS[Number(p.date.slice(5, 7)) - 1]} ${p.date.slice(2, 4)}` : fmtDay(p.date, false);
  for (let i = 0; i < n; i += every) {
    const anchor = n === 1 ? "middle" : x(i) < M.left + 24 ? "start" : x(i) > W - M.right - 24 ? "end" : "middle";
    svg.append(svgEl("text", { x: x(i), y: H - 8, class: "lc-axis", "text-anchor": anchor }, label(periods[i])));
  }

  const dots = n === 1 || iw / (n - 1) >= 14; // markers only when they don't crowd
  const ends: { x: number; y: number; ly: number; name: string }[] = []; // the end labels; ly: where the name goes
  series.forEach((s, k) => {
    const coords = vals[k].map((v, i): [number, number] | null => (v === null ? null : [x(i), y(v)]));
    const present = coords.filter((c) => c !== null);
    // The projection starts at the recorded amount of its first period, so a
    // plan due in it shows as a step there. It goes under the recorded line.
    const plan = plans[k].map((v, i): [number, number] | null => (v === null ? null : [x(i), y(v)])).filter((c) => c !== null);
    if (plan.length) {
      const from = coords[plans[k].findIndex((v) => v !== null)];
      svg.append(svgEl("path", { d: "M" + [...(from ? [from] : []), ...plan].map((c) => `${c[0].toFixed(1)},${c[1].toFixed(1)}`).join("L"), class: "lc-line lc-projected " + s.cls }));
      if (dots) for (const [px, py] of plan) svg.append(svgEl("circle", { cx: px, cy: py, r: 3, class: "lc-dot lc-projected " + s.cls }));
    }
    const end = plan.at(-1) || present.at(-1);
    if (end) ends.push({ x: end[0], y: end[1], ly: 0, name: s.name });
    if (!present.length) return;
    // A gap (no point for a period) breaks the line.
    let d = "", pen = false;
    for (const c of coords) {
      if (!c) { pen = false; continue; }
      d += `${pen ? "L" : "M"}${c[0].toFixed(1)},${c[1].toFixed(1)}`;
      pen = true;
    }
    // The fill shows the size of the amount, so only from a zero on the axis (issue #320).
    if (s.area && yt.min <= 0 && yt.max >= 0 && present.length > 1 && present.length === coords.length) {
      const base = y(0);
      svg.append(svgEl("path", { d: `${d}L${present[present.length - 1][0].toFixed(1)},${base.toFixed(1)}L${present[0][0].toFixed(1)},${base.toFixed(1)}Z`, class: "lc-area " + s.cls }));
    }
    svg.append(svgEl("path", { d, class: "lc-line " + s.cls }));
    if (dots) for (const [px, py] of present) svg.append(svgEl("circle", { cx: px, cy: py, r: 3, class: "lc-dot " + s.cls }));
  });
  if (endLabels) {
    // Stack the names in the order of their line ends, at least a line apart.
    ends.sort((a, b) => a.y - b.y);
    const gap = 13, top = M.top + 5, bottom = M.top + ih - 5;
    ends.forEach((e, i) => { e.ly = Math.max(e.y, i ? ends[i - 1].ly + gap : top); });
    for (let i = ends.length - 1; i >= 0; i--) {
      ends[i].ly = Math.min(ends[i].ly, i < ends.length - 1 ? ends[i + 1].ly - gap : bottom);
    }
    const chars = Math.max(4, Math.floor((M.right - 10) / 6.5));
    for (const e of ends) {
      const text = e.name.length > chars ? e.name.slice(0, chars - 1) + "…" : e.name;
      const t = svgEl("text", { x: e.x + 8, y: e.ly, class: "lc-end", "dominant-baseline": "middle" }, text);
      if (text !== e.name) t.append(svgEl("title", {}, e.name));
      svg.append(t);
    }
  }

  // Hover / touch: a crosshair on the nearest period and a tooltip.
  const cross = svgEl("line", { y1: M.top, y2: M.top + ih, class: "lc-cross", visibility: "hidden" });
  const focus = series.map((s) => svgEl("circle", { r: 5, class: "lc-focus " + s.cls, visibility: "hidden" }));
  const hit = svgEl("rect", { x: M.left - 6, y: M.top, width: iw + 12, height: ih, class: "lc-hit" });
  svg.append(cross, ...focus, hit);
  const tip = el("div", "lc-tip");
  tip.hidden = true;
  box.append(svg, tip);

  const last = Math.max(...series.map((s) => Math.max(s.points.length, s.projected.length))) - 1; // the last period with a point
  const show = (ev: PointerEvent) => {
    if (last < 0) return;
    const r = svg.getBoundingClientRect();
    const px = ((ev.clientX - r.left) / r.width) * W;
    const i = n === 1 ? 0 : Math.max(0, Math.min(last, Math.round(((px - M.left) / iw) * (n - 1))));
    const cx = x(i);
    cross.setAttribute("x1", String(cx)); cross.setAttribute("x2", String(cx));
    cross.setAttribute("visibility", "visible");
    let cy = M.top + ih;
    series.forEach((s, k) => {
      const v = vals[k][i] ?? plans[k][i];
      if (v == null) { focus[k].setAttribute("visibility", "hidden"); return; }
      focus[k].setAttribute("cx", String(cx)); focus[k].setAttribute("cy", String(y(v)));
      focus[k].setAttribute("visibility", "visible");
      cy = Math.min(cy, y(v));
    });
    tip.replaceChildren();
    tip.append(el("div", "lc-tip-when", periodText(periods[i], interval)));
    // A projected amount is shown where it differs from the recorded one.
    const planAt = (s: ChartSeries) => { const p = s.projected[i]; return p && p.amount !== s.points[i]?.amount ? p : null; };
    if (!many) {
      const s = series[0], p = s.points[i], plan = planAt(s);
      if (p) {
        tip.append(el("div", "lc-tip-amt", `${s.liability ? "Debt" : "Balance"} ${fmtNeg(p.amount)} ${s.currency}`));
        const moves: string[] = [];
        if (!isZero(p.money_in)) moves.push(`In ${fmtAmount(p.money_in)}`);
        if (!isZero(p.money_out)) moves.push(`Out ${fmtAmount(p.money_out)}`);
        moves.push(`${p.count} transaction${p.count === 1 ? "" : "s"}`);
        tip.append(el("div", "muted", moves.join(" · ")));
      }
      if (plan) {
        tip.append(el("div", "lc-tip-amt", `Projected ${s.liability ? "debt" : "balance"} ${fmtNeg(plan.amount)} ${s.currency}`));
        if (plan.count) tip.append(el("div", "muted", `${plan.count} planned`));
      }
    } else {
      // Highest first, like the lines.
      const rows = series.flatMap((s, k) => [
        { s, p: s.points[i], v: vals[k][i], projected: false }, { s, p: planAt(s), v: plans[k][i], projected: true },
      ]).flatMap(({ s, p, v, projected }) => (p && v != null ? [{ s, p, v, projected }] : []))
        .sort((a, b) => b.v - a.v);
      for (const { s, p, projected } of rows) {
        const row = el("div", "lc-tip-row"), what = [...(projected ? ["projected"] : []), ...(s.liability ? ["debt"] : [])].join(" ");
        row.append(swatch(s.cls + (projected ? " lc-projected" : "")), el("span", "lc-tip-name", s.name + (what ? ` (${what})` : "")),
          el("span", "lc-tip-amt", `${fmtNeg(p.amount)} ${s.currency}`));
        tip.append(row);
      }
    }
    tip.hidden = false;
    const tw = tip.offsetWidth, scale = r.width / W;
    let left = cx * scale + 12;
    if (left + tw > r.width) left = cx * scale - tw - 12;
    tip.style.left = Math.max(0, left) + "px";
    tip.style.top = Math.max(0, cy * scale - tip.offsetHeight - 8) + "px";
  };
  const hide = () => {
    tip.hidden = true;
    cross.setAttribute("visibility", "hidden");
    for (const f of focus) f.setAttribute("visibility", "hidden");
  };
  hit.addEventListener("pointermove", show);
  hit.addEventListener("pointerdown", show);
  hit.addEventListener("pointerleave", hide);
}

$form("#rm-filter-form").addEventListener("submit", (ev) => {
  ev.preventDefault();
  if (!rmSel._balances?.length || invalidRange("rm")) return;
  rmQuery();
  loadBalanceMovement();
});
rmSel.addEventListener("change", () => rmSel.form?.requestSubmit());
rmInterval.addEventListener("change", () => rmInterval.form?.requestSubmit());

document.querySelectorAll<HTMLElement>("#rm-filter-form [data-preset]").forEach((btn) => {
  btn.addEventListener("click", () => {
    if (!rmSel._balances?.length) return;
    const { from, to } = presetRange(btn.dataset.preset);
    $input("#rm-from").value = from;
    $input("#rm-to").value = to;
    rmQuery();
    loadBalanceMovement();
  });
});

// ---- Budgets (issue #250) ----------------------------------------------------

// The month lives in the URL (?month=YYYY-MM); no query = this month.
const isYM = (s: string | null): s is string => /^\d{4}-(0[1-9]|1[0-2])$/.test(s || "");
const ym = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}`;
function shiftMonth(month: string, by: number) {
  const [y, m] = month.split("-").map(Number);
  return ym(new Date(y, m - 1 + by, 1));
}
function monthTitle(month: string) {
  const [y, m] = month.split("-").map(Number);
  try { return new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" }); } catch (_) { return month; }
}
// The device's time zone: an IANA name, or its current UTC offset.
function deviceTZ() {
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (tz) return tz;
  } catch (_) { /* old browser */ }
  const off = -new Date().getTimezoneOffset();
  return `${off >= 0 ? "+" : "-"}${pad(Math.floor(Math.abs(off) / 60))}:${pad(Math.abs(off) % 60)}`;
}

type Budget = BudgetsReport["budgets"][number];

// By how much spent and planned together go over the budget, as a decimal
// string; "" when they don't, or when spent alone already does.
function plannedOver(b: Budget) {
  if (b.over_budget || !b.spent_minor) return "";
  const over = BigInt(b.spent_minor) + BigInt(b.planned_minor) - BigInt(b.budget_minor);
  if (over <= 0n) return "";
  const scale = (b.budget.split(".")[1] || "").length;
  const digits = String(over).padStart(scale + 1, "0");
  return scale ? `${digits.slice(0, -scale)}.${digits.slice(-scale)}` : digits;
}

async function enterBudgets(query: URLSearchParams) {
  let month = query.get("month");
  if (!isYM(month)) {
    month = ym(new Date());
    App.replaceQuery(new URLSearchParams({ month }).toString());
  }
  $input("#rbu-month").value = month;
  await loadBudgets();
}

async function loadBudgets() {
  const myGen = ++gen;
  const month = $input("#rbu-month").value;
  document.querySelector('#rbu-filter-form [data-month="0"]')!.setAttribute("aria-pressed", String(month === ym(new Date())));
  await App.loadCurrencies(); // currency flags
  const params = new URLSearchParams({ month, tz: deviceTZ() });
  const body = await fetchReport<BudgetsReport>("/api/reports/budgets?" + params, myGen);
  if (!body) return;
  const list = body.budgets || [];
  if (!list.length) {
    statusEl.textContent = "No category has a budget yet. Edit an expense category to set its monthly budget.";
    return;
  }
  // Overspent first, then the closest to it (issue #330).
  const used = (b: Budget) => (b.spent === null ? -1 : num(b.spent) / (num(b.budget) || 1));
  list.sort((a, b) => used(b) - used(a));
  const oneCurrency = new Set(list.map((b) => b.currency)).size === 1;
  bodyEl.append(el("p", "report-range muted",
    `Month: ${monthTitle(body.month)}` + (oneCurrency ? ` · amounts in ${App.currencyText(list[0].currency)}` : "")));
  const over = list.filter((b) => b.over_budget).length;
  if (over) bodyEl.append(el("p", "report-net neg-text", `${over} categor${over === 1 ? "y is" : "ies are"} over budget.`));
  const willBeOver = list.filter(plannedOver).length;
  if (willBeOver) bodyEl.append(el("p", "report-net warn-text", `${willBeOver} categor${willBeOver === 1 ? "y goes" : "ies go"} over budget with planned spending.`));
  // Missing exchange rates are stated once (issue #277); each budget still
  // shows what it could count, and lists what it couldn't.
  if (body.conversion_error) {
    const note = el("p", "report-notice", `Some spending isn't counted: ${body.conversion_error}. ` +
      "Each budget shows what it could count and lists the rest in its own currency.");
    note.setAttribute("role", "status");
    bodyEl.append(note);
  }
  if (list.some((b) => b.planned_unconverted.length)) {
    const note = el("p", "report-notice", "Some planned spending isn't counted, because an exchange rate is missing. " +
      "It is listed on its budget in its own currency.");
    note.setAttribute("role", "status");
    bodyEl.append(note);
  }
  const chart = el("div", "bar-chart budget-chart");
  chart.setAttribute("role", "list");
  chart.setAttribute("aria-label", `Budgets for ${monthTitle(body.month)}`);
  // Every bar has the same scale, with room past the budget (up to twice it)
  // when one is overspent, or will be with its planned expenses; a mark on
  // each bar shows where the budget ends.
  const plannedPart = (b: Budget) => num(b.planned) / (num(b.budget) || 1);
  const scale = Math.min(2, Math.max(1, ...list.map((b) => used(b) + plannedPart(b))));
  for (const b of list) {
    const row = el("div", "bar-row");
    row.setAttribute("role", "listitem");
    row.dataset.uid = b.category_uid;
    const label = el("div", "bar-label");
    label.append(el("span", "bar-name", b.category_name));
    label.append(el("span", "bar-sub muted", `Budget ${fmtAmount(b.budget)}${oneCurrency ? "" : " " + App.currencyText(b.currency)}`));
    const track = el("div", "bar-track");
    const value = el("div", "bar-value");
    if (b.spent === null) { // an older server: nothing could be counted
      track.classList.add("bar-unknown");
      value.append(el("span", "bar-amount", "—"));
      value.append(el("span", "bar-note muted", b.error || "exchange rate unavailable"));
      row.title = `${b.category_name}: ${b.error || ""}`;
    } else {
      const pct = b.percent || 0;
      // Spending without an exchange rate: the bar shows what was counted
      // over a hatched track, since the rest of it is unknown.
      const uncounted = (b.unconverted || []).map((u) => `${fmtAmount(u.amount)} ${u.currency}`).join(", ");
      if (uncounted) track.classList.add("bar-partial");
      const fill = el("div", "bar-fill " + (b.over_budget ? "bar-expense" : pct >= 80 ? "bar-warn" : "bar-income"));
      const w = Math.min(100, (used(b) / scale) * 100);
      fill.style.width = (w > 0 && w < 0.5 ? 0.5 : w) + "%";
      track.append(fill);
      const plannedW = Math.min(100 - w, (plannedPart(b) / scale) * 100);
      if (plannedW > 0) {
        const planned = el("div", fill.className + " bar-planned");
        planned.style.left = w + "%";
        planned.style.width = Math.max(0.5, plannedW) + "%";
        track.append(planned);
      }
      if (scale > 1) {
        const limit = el("div", "bar-limit");
        limit.style.left = 100 / scale + "%";
        track.append(limit);
      }
      value.append(el("span", "bar-amount", `${fmtAmount(b.spent)} · ${pct}%`));
      if (b.over_budget) {
        value.append(el("span", "bar-note neg-text", `${fmtAmount(String(b.remaining).slice(1))} over`));
      } else if (uncounted) {
        value.append(el("span", "bar-note warn-text", `+ ${uncounted} not counted`));
      } else {
        value.append(el("span", "bar-note muted", `${fmtAmount(b.remaining)} left`));
      }
      if (!isZero(b.planned)) value.append(el("span", "bar-note muted", `+ ${fmtAmount(b.planned)} planned`));
      const over = plannedOver(b);
      if (over) value.append(el("span", "bar-note warn-text", `${fmtAmount(over)} over with planned`));
      const plannedUncounted = b.planned_unconverted.map((u) => `${fmtAmount(u.amount)} ${u.currency}`).join(", ");
      if (plannedUncounted) value.append(el("span", "bar-note warn-text", `+ ${plannedUncounted} planned, not counted`));
      row.title = `${b.category_name}: spent ${uncounted ? "at least " : ""}${b.spent} of ${b.budget} ${b.currency} (${pct}%), ${b.count} transaction${b.count === 1 ? "" : "s"}` +
        (uncounted ? `; ${uncounted} not counted (${b.error})` :
          b.other_currencies && b.other_currencies.length ? `, incl. ${b.other_currencies.join(", ")} converted` : "") +
        (b.planned_count ? `; ${b.planned} planned, ${b.planned_count} transaction${b.planned_count === 1 ? "" : "s"}` : "");
    }
    track.setAttribute("aria-hidden", "true");
    row.append(label, track, value);
    chart.append(row);
  }
  const sec = el("section", "report-currency");
  sec.append(chart);
  bodyEl.append(sec);
  if (body.rates && body.rates.length) {
    bodyEl.append(el("p", "muted small report-rates", "Converted at the exchange rate of each day: " + ratesText(body.rates)));
  }
}

function showMonth(month: string) {
  $input("#rbu-month").value = month;
  App.replaceQuery(new URLSearchParams({ month }).toString());
  loadBudgets();
}

$form("#rbu-filter-form").addEventListener("submit", (ev) => {
  ev.preventDefault();
  const month = $input("#rbu-month").value;
  if (!isYM(month)) {
    statusEl.textContent = "Pick a month.";
    return;
  }
  showMonth(month);
});

document.querySelectorAll<HTMLElement>("#rbu-filter-form [data-month]").forEach((btn) => {
  btn.addEventListener("click", () => {
    const by = Number(btn.dataset.month);
    const cur = isYM($input("#rbu-month").value) ? $input("#rbu-month").value : ym(new Date());
    showMonth(by === 0 ? ym(new Date()) : shiftMonth(cur, by));
  });
});

// ---- Investments (issue #497) ------------------------------------------------

// ?balance=<uid>[,<uid>…]&hidden=1: the assets picked, left out while all of
// them are (balance= is none of them), and whether sold and hidden ones are
// offered. The figures are explained in docs/investment-summary.md.

const riSel = $select("#ri-balance");
const riHidden = $input("#ri-hidden");
let riAssets: Balance[] = []; // every other_asset, hidden ones included

Multiselect.enhance(riSel, { noun: "asset", nouns: "assets" });

const riUIDs = () => [...riSel.selectedOptions].map((o) => o.value).filter(Boolean);
const riAll = () => riUIDs().length === (riSel._balances || []).length;

// Offers the assets the checkbox allows, with those in keep selected.
function offerAssets(keep: string[]): number {
  return setBalanceOptions(riSel, riAssets.filter((b) => riHidden.checked || !b.hidden), keep,
    riAssets.length ? "Only sold or hidden assets" : "No assets yet");
}

async function enterInvestments(query: URLSearchParams) {
  const myGen = ++gen;
  riHidden.checked = query.get("hidden") === "1";
  riAssets = [];
  offerAssets([]);
  statusEl.textContent = "Loading…";
  const { body, error } = await getReport<BalanceList>("/api/balances?include_hidden=true");
  if (myGen !== gen || !location.pathname.endsWith("/investment-summary")) return;
  if (!body) {
    statusEl.textContent = error;
    return;
  }
  riAssets = (body.balances || []).filter((b) => b.type === "other_asset");
  const asked = (query.get("balance") || "").split(",").map((s) => s.trim()).filter(Boolean);
  const dropped = offerAssets(asked);
  // No choice in the link, or nothing left of it: all of them.
  if (!riUIDs().length && (asked.length || !query.has("balance"))) selectAssets(() => true);
  riQuery();
  const loading = loadInvestments();
  const reportGen = gen;
  await loading;
  if (currentReport(reportGen) && (riUIDs().length || bodyEl.childElementCount)) noteDropped(dropped, "asset", riHidden.checked ? "" : "Tick “Include sold and hidden assets” to report on hidden ones.");
}

function selectAssets(pick: (uid: string) => boolean) {
  for (const o of riSel.options) o.selected = o.value !== "" && pick(o.value);
  riSel._msel?.sync();
}

function riQuery() {
  const q = new URLSearchParams();
  if (!riAll()) q.set("balance", riUIDs().join(","));
  if (riHidden.checked) q.set("hidden", "1");
  App.replaceQuery(q.toString());
}

async function loadInvestments() {
  const myGen = ++gen;
  bodyEl.replaceChildren();
  const uids = riUIDs();
  if (!uids.length) {
    const hidden = riAssets.length;
    statusEl.textContent = (riSel._balances || []).length ? "Choose at least one asset."
      : hidden ? `${hidden === 1 ? "Your only asset is" : `All ${hidden} of your assets are`} sold or hidden. Tick “Include sold and hidden assets” to see ${hidden === 1 ? "it" : "them"}.`
        : "No assets yet. Add what you invest in, such as a fund, shares or gold, as a balance of type “Other asset”, then record its purchases, returns and sales.";
    if (!hidden) bodyEl.append(App.link("Add a balance", "/balances/new", "button"));
    return;
  }
  await App.loadCurrencies(); // currency flags
  const params = new URLSearchParams({ tz: deviceTZ() });
  if (!riAll()) params.set("balance_uid", uids.join(","));
  else if (riHidden.checked) params.set("include_hidden", "true");
  const body = await fetchReport<InvestmentSummaryReport>("/api/reports/investment-summary?" + params, myGen);
  if (!body) return;
  const assets = body.assets || [];
  if (!assets.length) {
    statusEl.textContent = "No assets to report on.";
    return;
  }

  // The server counts the hidden ones only when no asset is named.
  const left = riHidden.checked ? 0 : riAssets.filter((b) => b.hidden).length;
  if (left) bodyEl.append(el("p", "muted small", `${left} sold or hidden asset${left === 1 ? " is" : "s are"} left out.`));

  // An asset's own missing rate keeps the totals from being combined too.
  const reason = body.conversion?.error || assets.filter((a) => a.error).map(assetError).join("; ") || null;
  const comb = combinedSection({ ...body, conversion: body.conversion && { ...body.conversion, error: reason } }, "the latest exchange rates");
  if (comb) {
    if (comb.data) {
      const { currency } = comb.data;
      fillInvestment(comb.sec, comb.data, assets.map((a) => ({
        asset: a, figures: a.converted, own: a.balance.currency === currency ? "" : `${signed(a.total_return ?? "0")} ${a.balance.currency}`,
      })));
      comb.sec.append(comb.note);
    }
    bodyEl.append(comb.sec);
  }
  for (const c of body.currencies || []) {
    bodyEl.append(currencyDetail(c.currency, !!comb?.data, [
      ["Money put in", fmtNeg(c.invested)], ["Current value", fmtNeg(c.value)],
      ["Total return", returnText(c), netCls(c.total_return ?? "0")],
    ], (sec) => fillInvestment(sec, c, assets.filter((a) => a.balance.currency === c.currency).map((a) => ({ asset: a, figures: a })))));
  }

  const sec = el("section", "report-currency");
  sec.append(el("h3", "report-cur", "Figures by asset"), el("p", "muted small", "Each asset is in its own currency."), investmentTable(assets));
  if (body.income_rates?.length) {
    sec.append(el("p", "muted small report-rates", `Returns paid in another currency are converted at the exchange rate of their day: ${ratesText(body.income_rates)}`));
  }
  bodyEl.append(sec);
}

const percentText = (p: string) => signed(p) + "%";
const returnText = (f: ReportInvestmentFigures) => (f.total_return === null ? "unavailable"
  : signed(f.total_return) + (f.return_percent === null ? "" : ` (${percentText(f.return_percent)})`));
const assetError = (a: ReportInvestmentAsset) => `${a.balance.name}: ${(a.error ?? "").replace(/\.$/, "")}`;

// fillInvestment draws the totals of one currency (or the combined ones) into
// sec, and a bar per asset. own: an asset's return in its own currency, when
// the bars are in another.
function fillInvestment(sec: HTMLElement, t: ReportInvestmentTotals, rows: { asset: ReportInvestmentAsset; figures: ReportInvestmentFigures | null; own?: string }[]) {
  const label = "Total return (income + sale results + value changes)";
  if (t.total_return === null) {
    const lead = el("p", "report-lead");
    lead.append(el("span", "report-lead-label muted", label), " ", el("strong", "report-lead-value muted", "Unavailable"));
    const why = el("p", "report-notice", `An exchange rate for a return is missing. ${rows.map((r) => r.asset).filter((a) => a.error).map(assetError).join("; ")}.`);
    why.setAttribute("role", "status");
    sec.append(lead, why);
  } else {
    const lead = netLine(label, t.total_return, t.currency);
    const pct = t.return_percent;
    lead.querySelector(".report-lead-value")?.append(" ", pct === null
      ? el("span", "report-lead-cur muted", "no percentage, as no money was put in")
      : el("span", "report-lead-percent " + netCls(pct), percentText(pct)));
    sec.append(lead);
  }
  const money = summaryList();
  money.item("Money put in", fmtNeg(t.invested));
  money.item("Current value", fmtNeg(t.value));
  money.item("Money taken out", fmtNeg(t.taken_out));
  const from = summaryList();
  from.item("Income", t.income === null ? "Unavailable" : signed(t.income), t.income === null ? "muted" : netCls(t.income));
  from.item("Sale results", signed(t.sale_result), netCls(t.sale_result));
  from.item("Value changes", signed(t.value_change), netCls(t.value_change));
  sec.append(money.summary, el("h4", "", "Where the return came from"), from.summary);

  // The largest gain first, down to the largest loss; unavailable ones last.
  const size = (f: ReportInvestmentFigures | null) => Number(f?.total_return ?? -Infinity);
  const bars = [...rows].sort((a, b) => size(b.figures) - size(a.figures) || 0);
  sec.append(el("h4", "", "Total return by asset"));
  sec.append(barChart(bars.map(({ asset, figures, own }) => ({
    label: asset.balance.name,
    sub: asset.sold ? "Sold" : asset.balance.hidden ? "Hidden" : "",
    amount: figures?.total_return ?? null,
    cls: "bar-asset", // red and hatched for a loss
    note: figures?.total_return == null ? "unavailable"
      : [figures.return_percent === null ? "" : percentText(figures.return_percent), own].filter(Boolean).join(" · "),
  })), { label: `Total return by asset in ${t.currency}`, signed: true }));
}

// Every figure of every asset; on a phone a block of labelled figures each.
function investmentTable(assets: ReportInvestmentAsset[]) {
  const wrap = el("div", "table-wrap");
  const table = el("table", "statement stack-table investment-table");
  const heads = ["Asset", "Total return", "Return %", "Money put in", "Current value", "Money taken out", "Income", "Sale results", "Value changes"];
  const hr = el("tr");
  heads.forEach((t, i) => {
    const th = el("th", i ? "num" : "", t);
    th.scope = "col";
    hr.append(th);
  });
  const thead = el("thead");
  thead.append(hr);
  const tbody = el("tbody");
  for (const a of assets) {
    const b = a.balance, tr = el("tr");
    const name = el("td", "details");
    name.append(App.link(b.name, `/balances/${encodeURIComponent(b.uid)}`, "balance-link"));
    if (a.sold || b.hidden) name.append(el("span", "badge hidden-badge", a.sold ? "sold" : "hidden"));
    name.append(el("span", "muted note-line", App.currencyText(b.currency)));
    tr.append(name);
    const cell = (value: string | null, text: (s: string) => string, cls = "", more: HTMLElement[] = []) => {
      const td = el("td", "num"), both = el("div", value === null ? "muted" : cls, value === null ? "Unavailable" : text(value));
      both.append(...more);
      td.append(both);
      tr.append(td);
    };
    const change = (value: string | null, text = signed, more?: HTMLElement[]) => cell(value, text, netCls(value ?? "0"), more);
    change(a.total_return);
    const noMoney = isNeg(a.invested) || isZero(a.invested);
    if (noMoney) tr.append(el("td", "num muted", "None"));
    else change(a.return_percent, percentText);
    cell(a.invested, fmtNeg);
    cell(a.value, fmtNeg);
    cell(a.taken_out, fmtNeg);
    // What it paid in each currency, when that is not just its own.
    const paid = a.income_by_currency.some((i) => i.currency !== b.currency) ? a.income_by_currency : [];
    change(a.income, signed, paid.map((i) => el("span", "muted own-amount", `${fmtNeg(i.amount)} ${i.currency}`)));
    change(a.sale_result);
    change(a.value_change);
    tbody.append(tr);

    const note = (...text: (string | Node)[]) => {
      const row = el("tr", "investment-note"), td = el("td", "details muted small");
      td.colSpan = heads.length;
      td.append(...text);
      row.append(td);
      tbody.append(row);
    };
    if (a.error) note(`Income and total return are unavailable: ${a.error.replace(/\.$/, "")}.`);
    if (noMoney) {
      note(`There is no percentage because this asset started at ${isNeg(a.invested) ? "less than 0" : "0"} and no money was put in. ` +
        "If it already had a value when you added it, open ",
        App.link("its transactions", `/balances/${encodeURIComponent(b.uid)}`), " and edit its beginning balance.");
    }
  }
  table.append(thead, tbody);
  App.labelCells(table);
  wrap.append(table);
  return wrap;
}

$form("#ri-filter-form").addEventListener("submit", (ev) => {
  ev.preventDefault();
  riQuery();
  loadInvestments();
});
riSel.addEventListener("change", () => riSel.form?.requestSubmit());
// Ticked, the sold and hidden assets join the choice; unticked, they leave it.
riHidden.addEventListener("change", () => {
  const chosen = new Set(riUIDs());
  offerAssets([]);
  selectAssets((uid) => chosen.has(uid) || !!riAssets.find((b) => b.uid === uid)?.hidden);
  riHidden.form?.requestSubmit();
});

// ---- Routes ----------------------------------------------------------------

function renderTabs(active: string) {
  const nav = $("#report-tabs");
  nav.replaceChildren();
  for (const r of REPORTS) {
    const a = App.link(r.title, `/reports/${r.id}`, "report-tab" + (r.id === active ? " active" : ""));
    if (r.id === active) a.setAttribute("aria-current", "page");
    nav.append(a);
  }
  // On a phone the tabs are one row that scrolls: bring the open one into view.
  requestAnimationFrame(() => {
    const a = nav.querySelector<HTMLElement>(".active");
    if (a) nav.scrollLeft += a.getBoundingClientRect().left - nav.getBoundingClientRect().left - (nav.clientWidth - a.offsetWidth) / 2;
  });
}

function showReport(r: Report, query: URLSearchParams) {
  rbReports = null;
  rbExport.disabled = true;
  renderTabs(r.id);
  document.querySelectorAll<HTMLElement>("#view-reports .report").forEach((d) => (d.hidden = d.id !== `report-${r.id}`));
  statusEl.textContent = "";
  bodyEl.replaceChildren();
  clearRangeError();
  return r.enter(query);
}

App.route("/reports", {
  view: "#view-reports", section: "reports", title: "Reports",
  enter: () => App.navigate(`/reports/${REPORTS[0].id}`, { replace: true }),
});
for (const r of REPORTS) {
  App.route(`/reports/${r.id}`, {
    view: "#view-reports", section: "reports", title: r.title,
    enter: (_params, query) => showReport(r, query),
  });
}
