// Reports page (issue #136): /reports/<id>, read-only summaries.
//
// To add a report: add it to REPORTS (id = the API's report id, the URL is
// /reports/<id>), add its #report-<id> block to index.html and its id to
// report.Catalog in pkg/report.
import { $, link } from "../../lib/dom";
import { markCurrent, navigate, route } from "../../lib/router";
import * as assetsLiabilities from "./assets-liabilities";
import * as balanceMovement from "./balance-movement";
import * as balanceTransactions from "./balance-transactions";
import * as budgets from "./budgets";
import * as incomeExpense from "./income-expense";
import * as investments from "./investments";
import { clearPage } from "./page";
import { clearRangeError } from "./range-form";

interface Report {
  id: string;
  title: string;
  enter: (query: URLSearchParams) => Promise<void> | undefined;
}

const REPORTS: Report[] = [
  { id: "income-expense", title: "Income & expenses", enter: incomeExpense.enter },
  { id: "assets-liabilities", title: "Assets & liabilities", enter: assetsLiabilities.enter },
  { id: "balance-transactions", title: "Balance transactions", enter: balanceTransactions.enter },
  { id: "balance-movement", title: "Balance movement", enter: balanceMovement.enter },
  { id: "budgets", title: "Budgets", enter: budgets.enter },
  { id: "investment-summary", title: "Investments", enter: investments.enter },
];

function renderTabs(activeID: string) {
  const nav = $("#report-tabs");
  nav.replaceChildren(...REPORTS.map(({ id, title }) => {
    const tab = link(title, `/reports/${id}`, "report-tab");
    markCurrent(tab, id === activeID);
    return tab;
  }));
  // On a phone the tabs are one row that scrolls: bring the open one into view.
  requestAnimationFrame(() => {
    const activeTab = nav.querySelector<HTMLElement>(".active");
    if (activeTab) nav.scrollLeft += activeTab.getBoundingClientRect().left - nav.getBoundingClientRect().left - (nav.clientWidth - activeTab.offsetWidth) / 2;
  });
}

function showReport({ id, enter }: Report, query: URLSearchParams) {
  renderTabs(id);
  document.querySelectorAll<HTMLElement>("#view-reports .report").forEach((block) => (block.hidden = block.id !== `report-${id}`));
  clearPage();
  clearRangeError();
  return enter(query);
}

const view = { view: "#view-reports", section: "reports" };
route("/reports", { ...view, title: "Reports", enter: () => navigate(`/reports/${REPORTS[0].id}`, { replace: true }) });
for (const report of REPORTS) {
  route(`/reports/${report.id}`, { ...view, title: report.title, enter: (_params, query) => showReport(report, query) });
}
