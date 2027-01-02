// Assets & liabilities.
import type { AssetsLiabilitiesReport, ReportAccountAmount, ReportCurrencyPosition } from "../../api";
import { isNegative } from "../../lib/decimal";
import { el } from "../../lib/dom";
import { fmtChange, fmtSigned } from "../../lib/format";
import { BALANCE_TYPE_LABEL } from "../../lib/labels";
import { barChart } from "./bar-chart";
import type { Bar } from "./bar-chart";
import { netClass, netLine, renderCurrencies } from "./currencies";
import { loadReport, showStatus } from "./page";

export async function enter() {
  const report = await loadReport<AssetsLiabilitiesReport>("/api/reports/assets-liabilities");
  if (!report) return;
  if (!report.currencies?.length) {
    showStatus("No balances yet.");
    return;
  }
  renderCurrencies(report, {
    ratesUsed: "the latest exchange rates",
    figures: ({ assets, liabilities, net }) => [["Assets", fmtSigned(assets)], ["Liabilities", fmtSigned(liabilities)], ["Net worth", fmtChange(net), netClass(net)]],
    fill: fillPosition,
  });
}

function fillPosition(parent: HTMLElement, position: ReportCurrencyPosition) {
  parent.append(
    netLine("Net worth (assets − liabilities)", position.net, position.currency),
    barChart(`Assets and liabilities in ${position.currency}`, [
      { label: "Assets", amount: position.assets, className: "bar-asset" },
      { label: "Liabilities", amount: position.liabilities, className: "bar-liability" },
    ]),
    el("h4", "", "By account"),
    barChart(`Balances by account in ${position.currency}`, (position.accounts || []).map(accountBar)),
  );
}

function accountBar(account: ReportAccountAmount): Bar {
  const isDebt = account.kind === "liability", negative = isNegative(account.amount);
  const original = account.original_currency && account.original_amount ? `${fmtSigned(account.original_amount)} ${account.original_currency}` : "";
  const state = isDebt ? (negative ? "in credit" : "debt") : (negative ? "overdrawn" : "");
  return {
    label: account.name,
    sub: BALANCE_TYPE_LABEL[account.type] || account.type,
    amount: account.amount,
    className: isDebt ? "bar-liability" : "bar-asset",
    note: [original, state].filter(Boolean).join(" · "),
  };
}
