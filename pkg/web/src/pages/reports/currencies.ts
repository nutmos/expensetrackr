// Reports with a section per currency. Income & expenses and assets &
// liabilities also start with an "All currencies" section converted into the
// base currency (issue #245).
import type { ExchangeRate, ReportConversion } from "../../api";
import { currencyText } from "../../lib/currencies";
import { fmtDay } from "../../lib/dates";
import { isNegative, isZero } from "../../lib/decimal";
import { el } from "../../lib/dom";
import { fmtChange } from "../../lib/format";
import { groupBy } from "../../lib/group-by";
import { reportBody, section, smallNote } from "./page";

export const BASE_CURRENCY_HINT = "The base currency can be changed in Settings.";

/** Red for a loss, green for a gain. */
export const netClass = (amount: string): string => (isZero(amount) ? "" : isNegative(amount) ? "neg-text" : "pos-text");

/** The answer of a report (net, net worth): first and largest (issue #326). */
export function netLine(label: string, amount: string, currency: string): HTMLElement {
  const value = el("span", "report-lead-value");
  value.append(el("strong", netClass(amount), fmtChange(amount)), " ", el("span", "report-lead-cur muted", currency));
  const line = el("p", "report-lead");
  line.append(el("span", "report-lead-label muted", label), " ", value);
  return line;
}

// ---- Exchange rates --------------------------------------------------------

// Where rates came from, for the notes under converted amounts.
const RATE_SOURCES: Partial<Record<string, string>> = { frankfurter: "European Central Bank via Frankfurter", currency_api: "currency-api" };

// "1 USD = 33.615 THB (06 Oct 2026)"; a pair converted at several daily rates
// is summarized as its range ("1 USD = 33.1–34.0 THB (12 daily rates from 01
// Oct 2026 to 31 Oct 2026)").
function pairText(rates: ExchangeRate[]) {
  const { from, to, rate, date } = rates[0];
  if (rates.length === 1) return `1 ${from} = ${rate} ${to} (${fmtDay(date)})`;
  const sorted = [...rates].sort((a, b) => Number(a.rate) - Number(b.rate)).map((each) => each.rate);
  const lowest = sorted[0], highest = sorted[sorted.length - 1];
  const dates = rates.map((each) => each.date).sort();
  return `1 ${from} = ${lowest === highest ? lowest : `${lowest}–${highest}`} ${to} ` +
    `(${rates.length} daily rates from ${fmtDay(dates[0])} to ${fmtDay(dates[dates.length - 1])})`;
}

/** The rate of each pair, then the sources. */
export function ratesText(rates: ExchangeRate[]): string {
  const pairs = [...groupBy(rates, ({ from, to }) => `${from} ${to}`).values()];
  const sources = [...new Set(rates.map(({ source }) => RATE_SOURCES[source] || source))];
  return `${pairs.map(pairText).join(" · ")}. Source: ${sources.join(", ")}.`;
}

// ---- Sections --------------------------------------------------------------

/** A figure of a currency's one-line summary. */
export type Figure = [label: string, text: string, className?: string];

interface CurrencyReport<T> {
  currencies: T[];
  /** Every currency converted into conversion.currency; null when a rate is missing. */
  combined: T | null;
  conversion: ReportConversion | null;
}

interface SectionParts<T> {
  /** At which rates the combined section is converted. */
  ratesUsed: string;
  figures: (part: T) => Figure[];
  /** Draws a currency's part (or the combined one) into its section. */
  fill: (parent: HTMLElement, part: T) => void;
}

/** Shows the combined section, when there is one, and a section per currency. */
export function renderCurrencies<T extends { currency: string }>(report: CurrencyReport<T>, parts: SectionParts<T>): void {
  const combined = combinedSection(report, parts);
  if (combined) reportBody.append(combined);
  const isDetail = combined !== null && report.combined !== null;
  for (const part of report.currencies) {
    const parent = isDetail ? currencyDetail(part.currency, parts.figures(part)) : section("report-currency", currencyText(part.currency));
    parts.fill(parent, part);
    reportBody.append(parent);
  }
}

// Only when the report has more than one currency, or one other than the
// target. When a rate is missing, a note says so instead.
function combinedSection<T extends { currency: string }>({ currencies, combined, conversion }: CurrencyReport<T>, { ratesUsed, fill }: SectionParts<T>) {
  if (!conversion || (currencies.length === 1 && currencies[0].currency === conversion.currency)) return null;
  const parent = section("report-currency report-combined", `All currencies · in ${currencyText(conversion.currency)}`);
  if (!combined) {
    parent.append(el("p", "muted", `Can't combine currencies: ${conversion.error || "exchange rates unavailable"}` +
      ". Each currency is shown on its own below; the base currency can be changed in Settings."));
    return parent;
  }
  fill(parent, combined);
  const rates = conversion.rates || [];
  parent.append(smallNote((rates.length ? `Converted at ${ratesUsed}: ${ratesText(rates)} ` : "") + BASE_CURRENCY_HINT, "report-rates"));
  return parent;
}

// Under a combined section, a currency is detail: one line of figures that
// opens to the whole section (issue #327).
function currencyDetail(code: string, figures: Figure[]) {
  const figureList = el("span", "report-figures");
  for (const [label, text, className] of figures) {
    const figure = el("span", "report-figure");
    figure.append(el("span", "muted", label), " ", el("strong", className, text));
    figureList.append(figure, " ");
  }
  const line = el("summary");
  line.append(el("h3", "report-cur", currencyText(code)), figureList);
  const details = el("details", "report-currency report-detail");
  details.append(line);
  return details;
}
