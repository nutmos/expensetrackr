// Income & expenses (issue #136).
import type { IncomeExpenseReport, ReportCategoryAmount, ReportCurrencyFlow } from "../../api";
import { setDateRange } from "../../lib/dates";
import { el } from "../../lib/dom";
import { countOf, fmtChange, fmtSigned } from "../../lib/format";
import { barChart, magnitude } from "./bar-chart";
import type { Bar } from "./bar-chart";
import { netClass, netLine, renderCurrencies } from "./currencies";
import { loadReport, reportBody, showStatus } from "./page";
import { rangeForm, rangeText } from "./range-form";

const form = rangeForm("r", { load });

export function enter(query: URLSearchParams) {
  form.setFromURL(query);
  return form.applyIfValid();
}

async function load() {
  const { from, to } = form.range();
  const params = new URLSearchParams();
  setDateRange(params, from, to); // whole days in this device's time zone
  const report = await loadReport<IncomeExpenseReport>("/api/reports/income-expense?" + params);
  if (!report) return;
  if (!report.currencies?.length) {
    showStatus(`No income or expenses (${rangeText(from, to)}).`);
    return;
  }
  // The filter shows the period; it is repeated only in print.
  reportBody.append(el("p", "report-range muted print-only", `Period: ${rangeText(from, to)}`));
  renderCurrencies(report, {
    ratesUsed: "the exchange rate of each day",
    figures: ({ income, expense, net }) => [["Income", fmtSigned(income)], ["Expenses", fmtSigned(expense)], ["Net", fmtChange(net), netClass(net)]],
    fill: fillFlow,
  });
}

function fillFlow(parent: HTMLElement, flow: ReportCurrencyFlow) {
  parent.append(
    netLine("Net (income − expenses)", flow.net, flow.currency),
    barChart(`Income and expenses in ${flow.currency}`, [
      { label: "Income", amount: flow.income, className: "bar-income", note: countOf(flow.income_count, "transaction") },
      { label: "Expenses", amount: flow.expense, className: "bar-expense", note: countOf(flow.expense_count, "transaction") },
    ]),
  );
  const columns = el("div", "report-cols");
  for (const [title, items, total, className] of [
    ["Expenses by category", flow.expense_by_category, flow.expense, "bar-expense"],
    ["Income by category", flow.income_by_category, flow.income, "bar-income"],
  ] as const) {
    if (!items?.length) continue; // the bars above already say 0
    const column = el("div", "report-col");
    column.append(el("h4", "", title), barChart(`${title} in ${flow.currency}`, items.map((item) => categoryBar(item, magnitude(total), className))));
    columns.append(column);
  }
  parent.append(columns);
}

function categoryBar(item: ReportCategoryAmount, total: number, className: string): Bar {
  const share = total > 0 ? `${Math.round((magnitude(item.amount) / total) * 1000) / 10}% · ` : "";
  return {
    label: item.category_name || (item.category_uid ? "(unknown category)" : "(no category)"),
    amount: item.amount,
    className,
    note: share + countOf(item.count, "transaction"),
  };
}
