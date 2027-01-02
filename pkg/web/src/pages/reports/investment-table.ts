// The Investments report's "Figures by asset": every figure of every asset; on
// a phone a block of labelled figures each.
import type { ReportInvestmentAsset } from "../../api";
import { currencyText } from "../../lib/currencies";
import { isNegative, isZero } from "../../lib/decimal";
import { cell, el, fillTable, link, scrollable } from "../../lib/dom";
import type { Column } from "../../lib/dom";
import { fmtChange, fmtSigned } from "../../lib/format";
import { netClass } from "./currencies";

const COLUMNS: Column[] = [
  ["Asset"], ["Total return", "num"], ["Return %", "num"], ["Money put in", "num"], ["Current value", "num"],
  ["Money taken out", "num"], ["Income", "num"], ["Sale results", "num"], ["Value changes", "num"],
];

export const percentText = (percent: string): string => fmtChange(percent) + "%";

const withoutPeriod = (text: string | null) => (text ?? "").replace(/\.$/, "");
export const assetError = ({ balance, error }: ReportInvestmentAsset): string => `${balance.name}: ${withoutPeriod(error)}`;

const assetPath = ({ balance }: ReportInvestmentAsset) => `/balances/${encodeURIComponent(balance.uid)}`;

export function investmentTable(assets: ReportInvestmentAsset[]): HTMLElement {
  const table = el("table", "statement stack-table investment-table");
  fillTable(table, COLUMNS, assets.flatMap((asset) => [assetRow(asset), ...assetNotes(asset)]));
  table.querySelectorAll<HTMLTableCellElement>("thead th").forEach((heading) => (heading.scope = "col"));
  return scrollable(table);
}

/** No money was put in, so there is no percentage. */
const hasNoMoney = ({ invested }: ReportInvestmentAsset) => isNegative(invested) || isZero(invested);

function assetRow(asset: ReportInvestmentAsset) {
  const row = el("tr");
  row.append(
    nameCell(asset),
    changeCell(asset.total_return),
    hasNoMoney(asset) ? cell("None", "num muted") : changeCell(asset.return_percent, percentText),
    figureCell(fmtSigned(asset.invested)),
    figureCell(fmtSigned(asset.value)),
    figureCell(fmtSigned(asset.taken_out)),
    incomeCell(asset),
    changeCell(asset.sale_result),
    changeCell(asset.value_change),
  );
  return row;
}

function nameCell(asset: ReportInvestmentAsset) {
  const { balance, sold } = asset;
  const details = el("td", "details");
  details.append(link(balance.name, assetPath(asset), "balance-link"));
  if (sold || balance.hidden) details.append(el("span", "badge hidden-badge", sold ? "sold" : "hidden"));
  details.append(el("span", "muted note-line", currencyText(balance.currency)));
  return details;
}

function figureCell(text: string, className = "", more: HTMLElement[] = []) {
  const figure = el("div", className, text);
  figure.append(...more);
  const element = el("td", "num");
  element.append(figure);
  return element;
}

/** A gain or a loss; null when an exchange rate for it is missing. */
const changeCell = (amount: string | null, toText = fmtChange, more?: HTMLElement[]) =>
  (amount === null ? figureCell("Unavailable", "muted", more) : figureCell(toText(amount), netClass(amount), more));

// With what it paid in each currency, when that is not just its own.
function incomeCell({ income, income_by_currency, balance }: ReportInvestmentAsset) {
  const paid = income_by_currency.some(({ currency }) => currency !== balance.currency) ? income_by_currency : [];
  return changeCell(income, fmtChange, paid.map(({ amount, currency }) => el("span", "muted own-amount", `${fmtSigned(amount)} ${currency}`)));
}

function assetNotes(asset: ReportInvestmentAsset) {
  const notes = [];
  if (asset.error) notes.push(noteRow(`Income and total return are unavailable: ${withoutPeriod(asset.error)}.`));
  if (hasNoMoney(asset)) {
    notes.push(noteRow(
      `There is no percentage because this asset started at ${isNegative(asset.invested) ? "less than 0" : "0"} and no money was put in. ` +
        "If it already had a value when you added it, open ",
      link("its transactions", assetPath(asset)), " and edit its beginning balance."));
  }
  return notes;
}

function noteRow(...content: (string | Node)[]) {
  const note = el("td", "details muted small");
  note.colSpan = COLUMNS.length;
  note.append(...content);
  const row = el("tr", "investment-note");
  row.append(note);
  return row;
}
