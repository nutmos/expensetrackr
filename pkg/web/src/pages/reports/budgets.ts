// Budgets (issue #250). The month lives in the URL (?month=YYYY-MM); no query
// = this month.
import type { BudgetsReport, ReportBudget } from "../../api";
import { currencyText } from "../../lib/currencies";
import { deviceTimeZone, toMonth } from "../../lib/dates";
import { decimalPlaces, fromMinor, isZero, withoutSign } from "../../lib/decimal";
import { $form, $input, el, withAttributes } from "../../lib/dom";
import { countOf, fmtAmount } from "../../lib/format";
import { replaceQuery } from "../../lib/router";
import { barRow, barWidth, emptyChart, magnitude } from "./bar-chart";
import { ratesText } from "./currencies";
import { loadReport, reportBody, setStatus, showStatus, smallNote } from "./page";
import { submitOnChange } from "./range-form";

const form = $form("#rbu-filter-form");
const monthInput = $input("#rbu-month");

// ---- Months ----------------------------------------------------------------

const isMonth = (text: string | null): text is string => /^\d{4}-(0[1-9]|1[0-2])$/.test(text || "");
const thisMonth = () => toMonth(new Date());
const firstDay = (month: string, shift = 0) => {
  const [year, monthNumber] = month.split("-").map(Number);
  return new Date(year, monthNumber - 1 + shift, 1);
};
function monthTitle(month: string) {
  try { return firstDay(month).toLocaleDateString(undefined, { month: "long", year: "numeric" }); } catch (_) { return month; }
}

function showMonth(month: string) {
  monthInput.value = month;
  replaceQuery(new URLSearchParams({ month }));
  return load();
}

export function enter(query: URLSearchParams) {
  const month = query.get("month");
  return showMonth(isMonth(month) ? month : thisMonth());
}

// ---- Amounts ---------------------------------------------------------------

const used = (budget: ReportBudget) => (budget.spent === null ? -1 : magnitude(budget.spent) / (magnitude(budget.budget) || 1));
const plannedPart = (budget: ReportBudget) => magnitude(budget.planned) / (magnitude(budget.budget) || 1);

// By how much spent and planned together go over the budget, as a decimal
// string; "" when they don't, or when spent alone already does.
function plannedOver({ over_budget, budget, budget_minor, spent_minor, planned_minor }: ReportBudget) {
  if (over_budget || !spent_minor) return "";
  const over = BigInt(spent_minor) + BigInt(planned_minor) - BigInt(budget_minor);
  return over > 0n ? fromMinor(over, decimalPlaces(budget)) : "";
}

/** Amounts left out for want of an exchange rate, in their own currencies. */
const listAmounts = (amounts: ReportBudget["unconverted"]) => (amounts || []).map(({ amount, currency }) => `${fmtAmount(amount)} ${currency}`).join(", ");

// ---- Page ------------------------------------------------------------------

async function load() {
  const month = monthInput.value;
  form.querySelector('[data-month="0"]')!.setAttribute("aria-pressed", String(month === thisMonth()));
  const report = await loadReport<BudgetsReport>("/api/reports/budgets?" + new URLSearchParams({ month, tz: deviceTimeZone() }));
  if (!report) return;
  // Overspent first, then the closest to it (issue #330).
  const budgets = [...(report.budgets || [])].sort((a, b) => used(b) - used(a));
  if (!budgets.length) {
    showStatus("No category has a budget yet. Edit an expense category to set its monthly budget.");
    return;
  }
  const oneCurrency = budgets.every(({ currency }) => currency === budgets[0].currency);
  const title = monthTitle(report.month);
  reportBody.append(
    el("p", "report-range muted", `Month: ${title}` + (oneCurrency ? ` · amounts in ${currencyText(budgets[0].currency)}` : "")),
    ...headlines(budgets),
    ...uncountedNotices(report),
  );
  // Every bar has the same scale, with room past the budget (up to twice it)
  // when one is overspent, or will be with its planned expenses.
  const scale = Math.min(2, Math.max(1, ...budgets.map((budget) => used(budget) + plannedPart(budget))));
  const chart = emptyChart(`Budgets for ${title}`, "budget-chart");
  chart.append(...budgets.map((budget) => budgetRow(budget, scale, oneCurrency)));
  const section = el("section", "report-currency");
  section.append(chart);
  reportBody.append(section);
  if (report.rates?.length) {
    reportBody.append(smallNote("Converted at the exchange rate of each day: " + ratesText(report.rates), "report-rates"));
  }
}

function headlines(budgets: ReportBudget[]) {
  const overCount = budgets.filter((budget) => budget.over_budget).length, willBeOverCount = budgets.filter(plannedOver).length;
  return [
    ...(overCount ? [el("p", "report-net neg-text", `${countOf(overCount, "category is", "categories are")} over budget.`)] : []),
    ...(willBeOverCount ? [el("p", "report-net warn-text", `${countOf(willBeOverCount, "category goes", "categories go")} over budget with planned spending.`)] : []),
  ];
}

// Missing exchange rates are stated once (issue #277); each budget still
// shows what it could count, and lists what it couldn't.
function uncountedNotices({ conversion_error, budgets }: BudgetsReport) {
  const texts = [
    conversion_error && `Some spending isn't counted: ${conversion_error}. ` +
      "Each budget shows what it could count and lists the rest in its own currency.",
    budgets.some((budget) => budget.planned_unconverted.length) && "Some planned spending isn't counted, because an exchange rate is missing. " +
      "It is listed on its budget in its own currency.",
  ];
  return texts.flatMap((text) => (text ? [withAttributes(el("p", "report-notice", text), { role: "status" })] : []));
}

function budgetRow(budget: ReportBudget, scale: number, oneCurrency: boolean) {
  const { row, track, value } = barRow(budget.category_name, `Budget ${fmtAmount(budget.budget)}${oneCurrency ? "" : " " + currencyText(budget.currency)}`);
  row.dataset.uid = budget.category_uid;
  track.setAttribute("aria-hidden", "true");
  if (budget.spent === null) { // an older server: nothing could be counted
    track.classList.add("bar-unknown");
    value.append(el("span", "bar-amount", "—"), el("span", "bar-note muted", budget.error || "exchange rate unavailable"));
    row.title = `${budget.category_name}: ${budget.error || ""}`;
    return row;
  }
  // Spending without an exchange rate: the bar shows what was counted over a
  // hatched track, since the rest of it is unknown.
  if (listAmounts(budget.unconverted)) track.classList.add("bar-partial");
  track.append(...budgetBars(budget, scale));
  value.append(el("span", "bar-amount", `${fmtAmount(budget.spent)} · ${budget.percent || 0}%`), ...budgetNotes(budget));
  row.title = budgetTitle(budget);
  return row;
}

// Spent, planned after it, and a mark where the budget ends.
function budgetBars(budget: ReportBudget, scale: number) {
  const className = "bar-fill " + (budget.over_budget ? "bar-expense" : (budget.percent || 0) >= 80 ? "bar-warn" : "bar-income");
  const spentWidth = Math.min(100, (used(budget) / scale) * 100);
  const spentBar = el("div", className);
  spentBar.style.width = barWidth(spentWidth);
  const bars = [spentBar];
  const plannedWidth = Math.min(100 - spentWidth, (plannedPart(budget) / scale) * 100);
  if (plannedWidth > 0) {
    const plannedBar = el("div", className + " bar-planned");
    plannedBar.style.left = spentWidth + "%";
    plannedBar.style.width = barWidth(plannedWidth);
    bars.push(plannedBar);
  }
  if (scale > 1) {
    const limitMark = el("div", "bar-limit");
    limitMark.style.left = 100 / scale + "%";
    bars.push(limitMark);
  }
  return bars;
}

function budgetNotes(budget: ReportBudget) {
  const uncounted = listAmounts(budget.unconverted), plannedUncounted = listAmounts(budget.planned_unconverted), over = plannedOver(budget);
  const note = (text: string, className: string) => el("span", `bar-note ${className}`, text);
  return [
    budget.over_budget ? note(`${fmtAmount(withoutSign(budget.remaining ?? ""))} over`, "neg-text")
      : uncounted ? note(`+ ${uncounted} not counted`, "warn-text")
      : note(`${fmtAmount(budget.remaining)} left`, "muted"),
    ...(isZero(budget.planned) ? [] : [note(`+ ${fmtAmount(budget.planned)} planned`, "muted")]),
    ...(over ? [note(`${fmtAmount(over)} over with planned`, "warn-text")] : []),
    ...(plannedUncounted ? [note(`+ ${plannedUncounted} planned, not counted`, "warn-text")] : []),
  ];
}

function budgetTitle(budget: ReportBudget) {
  const uncounted = listAmounts(budget.unconverted);
  return `${budget.category_name}: spent ${uncounted ? "at least " : ""}${budget.spent} of ${budget.budget} ${budget.currency} (${budget.percent || 0}%), ${countOf(budget.count, "transaction")}` +
    (uncounted ? `; ${uncounted} not counted (${budget.error})`
      : budget.other_currencies?.length ? `, incl. ${budget.other_currencies.join(", ")} converted` : "") +
    (budget.planned_count ? `; ${budget.planned} planned, ${countOf(budget.planned_count, "transaction")}` : "");
}

// ---- Init ------------------------------------------------------------------

form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  if (isMonth(monthInput.value)) showMonth(monthInput.value);
  else setStatus("Pick a month.");
});
submitOnChange(monthInput);
for (const monthBtn of form.querySelectorAll<HTMLElement>("[data-month]")) {
  monthBtn.addEventListener("click", () => {
    const shift = Number(monthBtn.dataset.month); // 0 = this month
    const from = shift && isMonth(monthInput.value) ? monthInput.value : thisMonth();
    showMonth(toMonth(firstDay(from, shift)));
  });
}
