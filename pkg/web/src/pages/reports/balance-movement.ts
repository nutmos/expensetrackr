// Balance movement (issue #246). ?interval=day|week|month, none = auto. One
// balance: its summary, a line chart and a table of the points. Several: one
// section with a summary row, a line and a table column per balance. Amounts
// are in the base currency (issue #381); without an exchange rate they stay
// in their own, with a section per currency, since those can't share an axis.
import type { BalanceMovementReport, ReportBalanceRef, ReportMovementPoint } from "../../api";
import { currencyText, loadCurrencies } from "../../lib/currencies";
import type { DateRange } from "../../lib/date-range";
import { deviceTimeZone, fmtDay, setDateRange, toDay } from "../../lib/dates";
import { isNegative, isZero, negate } from "../../lib/decimal";
import { $select, cell, el, fillTable, scrollable } from "../../lib/dom";
import type { Column } from "../../lib/dom";
import { countOf, fmtAmount, fmtChange, fmtSigned } from "../../lib/format";
import { groupBy } from "../../lib/group-by";
import { BALANCE_TYPE_LABEL } from "../../lib/labels";
import { mapLimit } from "../../lib/request";
import { amountName, summaryList } from "../statement";
import { balancePicker } from "./balance-picker";
import { FETCH_AT_ONCE } from "./balance-transactions";
import { BASE_CURRENCY_HINT, netClass, ratesText } from "./currencies";
import { addChart, forgetCharts, periodText, swatch } from "./line-chart";
import type { ChartSeries, Interval, Period } from "./line-chart";
import { getReport, loadReport, reportBody, section, showStatus, smallNote, statementHead, visits } from "./page";
import type { Loaded } from "./page";
import { rangeForm, rangeText, submitOnChange } from "./range-form";

/** A movement as shown: in the base currency, with the balance's own amounts in original when they differ. */
interface MovementView extends BalanceMovementReport {
  original?: BalanceMovementReport;
}

const INTERVALS = ["auto", "day", "week", "month"];
const COLOR_COUNT = 8; // .lc-s1 … .lc-s8 (style.css); past that, dashed lines
const NOTHING_KNOWN = "This range is after today, so there is nothing to draw yet.";

const intervalSelect = $select("#rm-interval");
const picker = balancePicker("#rm-balance");
const form = rangeForm("rm", {
  load,
  query: () => ({ ...picker.query(), ...(intervalSelect.value === "auto" ? {} : { interval: intervalSelect.value }) }),
});
submitOnChange(intervalSelect);

export async function enter(query: URLSearchParams) {
  form.setFromURL(query);
  const interval = query.get("interval") ?? "";
  intervalSelect.value = INTERVALS.includes(interval) ? interval : "auto";
  await picker.setFromURL(query);
  await form.applyIfValid();
  picker.noteDropped();
}

// ---- Loading ---------------------------------------------------------------

function movementURL(uid: string, { from, to }: DateRange, interval: string) {
  // Always with the projection: the server leaves it out of a range that ends before today.
  const params = new URLSearchParams({ balance_uid: uid, interval, tz: deviceTimeZone(), projected: "true" });
  setDateRange(params, from, to); // whole days in this device's time zone
  return "/api/reports/balance-movement?" + params;
}

async function load() {
  forgetCharts();
  const uids = picker.uids(), range = form.range();
  if (!uids.length) {
    visits.cancel();
    picker.showNothingChosen();
  } else if (uids.length === 1) {
    const movement = await loadReport<BalanceMovementReport>(movementURL(uids[0], range, intervalSelect.value));
    if (movement) showOne(movement, range);
  } else {
    const movements = await loadMany(uids, range, intervalSelect.value);
    if (movements) showMany(movements, range);
  }
}

const startOf = (movement: BalanceMovementReport) => movement.points?.[0]?.date || "";

async function loadMany(uids: string[], range: DateRange, interval: string): Promise<BalanceMovementReport[] | null> {
  const isCurrent = visits.begin();
  await loadCurrencies();
  if (!isCurrent()) return null;

  // The movements of these balances, or null once the page says what failed.
  async function fetchAll(balanceUIDs: string[], ofRange: DateRange, everyInterval: string) {
    showStatus("Loading…");
    const results: Loaded<BalanceMovementReport>[] = await mapLimit(balanceUIDs, FETCH_AT_ONCE, (uid) => getReport<BalanceMovementReport>(movementURL(uid, ofRange, everyInterval)));
    if (!isCurrent()) return null;
    const failed = results.findIndex((result) => result.error);
    showStatus(failed < 0 ? "" : `${picker.nameOf(balanceUIDs[failed])}: ${results[failed].error}`);
    return failed < 0 ? results.flatMap(({ body }) => body ?? []) : null;
  }

  const movements = await fetchAll(uids, range, interval);
  if (!movements) return null;

  // With no "From" each balance starts at its own first transaction (and
  // "Auto" picks an interval for that span): load the others again from the
  // earliest start at its interval, so that the points line up.
  const [earliest] = movements.filter(startOf).sort((a, b) => startOf(a).localeCompare(startOf(b)));
  if (!earliest) return movements;
  const linesUp = (movement: BalanceMovementReport) => startOf(movement) === startOf(earliest) && movement.interval === earliest.interval;
  const again = uids.filter((_, i) => !linesUp(movements[i]));
  if (!again.length) return movements;
  const reloaded = await fetchAll(again, { from: startOf(earliest), to: range.to }, earliest.interval);
  return reloaded && movements.map((movement, i) => (linesUp(movement) ? movement : reloaded[again.indexOf(uids[i])]));
}

// ---- Base currency ---------------------------------------------------------

// The movements in the base currency and the note on the rates used; or, when
// a rate is missing, unchanged and the note says why.
function inBaseCurrency(movements: BalanceMovementReport[]): { views: MovementView[]; note?: HTMLElement } {
  const base = movements[0].conversion.currency;
  if (movements.every(({ balance }) => balance.currency === base)) return { views: movements };
  const missing = [...new Set(movements.filter(({ converted }) => !converted).map(({ balance }) => balance.currency))].sort();
  if (missing.length) {
    return {
      views: movements,
      note: el("p", "muted report-rates", `Can't show amounts in ${base}: no exchange rate for ${missing.join(", ")}. ` +
        "Amounts are in each balance's own currency; the base currency can be changed in Settings."),
    };
  }
  const rates = new Map(movements.flatMap(({ conversion }) => conversion.rates).map((rate) => [`${rate.from} ${rate.rate} ${rate.date}`, rate]));
  return {
    views: movements.map((movement) => (movement.balance.currency === base ? movement : convertedView(movement))),
    note: smallNote(`Every amount is converted at the latest exchange rate, whatever its date: ${ratesText([...rates.values()])} ${BASE_CURRENCY_HINT}`, "report-rates"),
  };
}

function convertedView(movement: BalanceMovementReport): MovementView {
  if (!movement.converted) return movement;
  const { currency, ...amounts } = movement.converted;
  const projection = movement.projection?.converted ? { ...movement.projection, ...movement.projection.converted } : null;
  return { ...movement, ...amounts, projection, balance: { ...movement.balance, currency }, original: movement };
}

// ---- Points ----------------------------------------------------------------

// The points up to today: nobody knows the balances of the days after it, so
// the line stops there (issue #319). Transactions dated in the future are
// real entries, so the line goes on to the last one of them.
function knownPoints<P extends ReportMovementPoint | null>(points: P[]): P[] {
  const today = toDay(new Date());
  const isKnown = (point: P) => point && (point.date <= today || point.count > 0);
  let knownCount = points.length;
  while (knownCount && !isKnown(points[knownCount - 1])) knownCount--;
  return points.slice(0, knownCount);
}

// The projected points, matched with periods by date. None when no planned
// transaction changes them, so that such a balance looks as recorded.
function projectedPoints({ projection }: BalanceMovementReport, periods: Period[]) {
  if (!projection?.count) return [];
  const byDate = new Map(projection.points.map((point) => [point.date, point]));
  return periods.map(({ date }) => byDate.get(date) || null);
}

// ---- Texts -----------------------------------------------------------------

/** What the periods span; the chosen range when there are none. */
const spanText = (periods: Period[], { from, to }: DateRange) =>
  (periods.length ? `${fmtDay(periods[0].date)} to ${fmtDay(periods[periods.length - 1].end_date)}` : rangeText(from, to));

const typeText = ({ balance, original }: MovementView) =>
  (BALANCE_TYPE_LABEL[balance.type] || balance.type) + (original ? ` in ${original.balance.currency}` : "");

// A converted amount's own, under it: "30.00 EUR".
const ownAmount = ({ original }: MovementView, amountOf: (movement: BalanceMovementReport) => string) =>
  (original ? [el("span", "muted note-line own-amount", `${fmtSigned(amountOf(original))} ${original.balance.currency}`)] : []);

const changeText = ({ balance, net }: BalanceMovementReport) => fmtChange(balance.kind === "liability" ? negate(net) : net);
const intervalTitle = (interval: Interval) => interval[0].toUpperCase() + interval.slice(1);
const orBlankIfZero = (amount: string | undefined) => (isZero(amount) ? "" : fmtAmount(amount));

// Where the planned transactions take a balance, in words: the lowest amount
// of an asset, the highest debt of a liability.
function projectionText({ projection, balance }: BalanceMovementReport) {
  if (!projection?.count) return [];
  const isDebt = balance.kind === "liability", worst = isDebt ? projection.high : projection.low;
  return [el("p", "report-projection", `${balance.name}: with ${countOf(projection.count, "planned transaction")}, ` +
    `the ${isDebt ? "highest projected debt" : "lowest projected balance"} is ${fmtSigned(worst.amount)} ${balance.currency} on ${fmtDay(worst.date)}` +
    `${!isDebt && isNegative(worst.amount) ? ", below zero" : ""}.`)];
}

// The projected end of a line, for a chart's label.
function projectedLabel({ name, projected, currency }: ChartSeries) {
  const last = projected.at(-1);
  return last ? [`${name} projected to be ${last.amount} ${currency} on ${fmtDay(last.end_date)}`] : [];
}

// ---- Legend and tables -----------------------------------------------------

function legendKey(className: string, name: string) {
  const key = el("span", "lc-key");
  key.append(swatch(className), el("span", "", name));
  return key;
}

/** The lines, when there is more than one, and the kinds of line, when some are projected. */
function legendOf(series: ChartSeries[]) {
  const keys = series.length > 1 ? series.map(({ className, name }) => legendKey(className, name)) : [];
  if (series.some(({ projected }) => projected.length)) keys.push(legendKey("lc-any", "Recorded"), legendKey("lc-any lc-projected", "Projected"));
  if (!keys.length) return [];
  const legend = el("div", "lc-legend");
  legend.setAttribute("aria-hidden", "true"); // the text and the tables name every line
  legend.append(...keys);
  return [legend];
}

/** The points as a table (accessible, and exact amounts), closed at first. */
function pointsTable(columns: Column[], rows: HTMLTableRowElement[]) {
  const table = el("table", "statement stack-table");
  fillTable(table, columns, rows);
  const details = el("details", "movement-table");
  details.append(el("summary", "", "Show as a table"), scrollable(table));
  return details;
}

const amountCell = (point: { amount: string } | null | undefined) => cell(point ? fmtSigned(point.amount) : "", "num");

// ---- One balance -----------------------------------------------------------

function showOne(movement: BalanceMovementReport, range: DateRange) {
  const { views: [view], note } = inBaseCurrency([movement]);
  const { balance, interval } = view;
  const name = amountName(balance.kind);
  const periods = view.points || [];
  const line: ChartSeries = {
    name: balance.name, currency: balance.currency, kind: balance.kind, className: balance.kind === "liability" ? "lc-debt" : "", area: true,
    points: knownPoints(periods), projected: projectedPoints(view, periods),
  };
  reportBody.append(
    statementHead(`${balance.name} · ${currencyText(balance.currency)}`,
      el("p", "report-range muted", `${typeText(view)} · Period: ${spanText(periods, range)} · ${countOf(periods.length, interval)}`)),
    summaryList([
      { label: `Opening ${name.toLowerCase()}`, value: fmtSigned(view.opening_amount), more: ownAmount(view, (each) => each.opening_amount) },
      { label: `Closing ${name.toLowerCase()}`, value: fmtSigned(view.closing_amount), more: ownAmount(view, (each) => each.closing_amount) },
      { label: "Change", value: changeText(view), className: netClass(view.net) },
      { label: "Lowest", value: `${fmtSigned(view.low.amount)} (${fmtDay(view.low.date)})` },
      { label: "Highest", value: `${fmtSigned(view.high.amount)} (${fmtDay(view.high.date)})` },
      { label: "Transactions", value: String(view.count) },
    ]),
    ...projectionText(view),
  );
  if (line.points.length || line.projected.length) {
    reportBody.append(...legendOf([line]));
    addChart(reportBody, { interval, periods, series: [line], label: oneLabel(view, line) });
    reportBody.append(onePointsTable(line, periods, interval));
  } else {
    reportBody.append(el("p", "group-empty", NOTHING_KNOWN));
  }
  if (note) reportBody.append(note);
}

function oneLabel({ balance, opening_amount, closing_amount }: MovementView, line: ChartSeries) {
  const known = line.points.filter((point) => point !== null);
  return [
    ...(known.length ? [`${amountName(balance.kind)} of ${balance.name} from ${fmtDay(known[0].date)} to ${fmtDay(known[known.length - 1].end_date)}: ` +
      `${opening_amount} to ${closing_amount} ${balance.currency}`] : []),
    ...projectedLabel(line),
  ].join("; ");
}

function onePointsTable({ kind, points, projected }: ChartSeries, periods: Period[], interval: Interval) {
  const name = amountName(kind);
  const columns: Column[] = [[intervalTitle(interval)], ["In", "num"], ["Out", "num"], ["Transactions", "num"], [name, "num"]];
  if (projected.length) columns.push([`Projected ${name.toLowerCase()}`, "num"]);
  return pointsTable(columns, periods.slice(0, Math.max(points.length, projected.length)).map((period, i) => {
    const point = points[i], row = el("tr");
    row.append(
      cell(periodText(period, interval), "time"),
      cell(orBlankIfZero(point?.money_in), "num pos-text"),
      cell(orBlankIfZero(point?.money_out), "num neg-text"),
      cell(point?.count ? String(point.count) : "", "num"),
      amountCell(point),
      ...(projected.length ? [amountCell(projected[i])] : []),
    );
    return row;
  }));
}

// ---- Several balances ------------------------------------------------------

type BalanceSeries = ChartSeries & { view: MovementView };

// A balance's color class: from its place among all the balances (not among
// the chosen ones), so a balance keeps its color when others are added or
// removed, and no two share one whatever their currencies. Past the eight
// colors, lines are dashed.
function colorClass({ uid }: ReportBalanceRef) {
  const place = picker.placeOf(uid);
  const dash = Math.floor(place / COLOR_COUNT) % 3;
  return `lc-s${(place % COLOR_COUNT) + 1}${dash ? ` lc-dash${dash}` : ""}`;
}

function seriesOf(view: MovementView, periods: Period[]): BalanceSeries {
  const { balance, points } = view;
  const byDate = new Map((points || []).map((point) => [point.date, point]));
  return {
    view, name: balance.name, currency: balance.currency, kind: balance.kind, className: colorClass(balance),
    points: knownPoints(periods.map(({ date }) => byDate.get(date) || null)), projected: projectedPoints(view, periods),
  };
}

function showMany(movements: BalanceMovementReport[], range: DateRange) {
  // The points of all the balances line up (see loadMany); the longest list
  // gives the periods, and points are matched by date.
  const periods = movements.map(({ points }) => points || []).reduce((longest, points) => (points.length > longest.length ? points : longest));
  const { interval } = movements[0];
  const head = el("div", "report-statement-head");
  head.append(el("p", "report-range muted", `${movements.length} balances · Period: ${spanText(periods, range)} · ${countOf(periods.length, interval)}`));
  reportBody.append(head);

  const { views, note } = inBaseCurrency(movements);
  const isConverted = views.some(({ original }) => original);
  if (note && !isConverted) reportBody.append(note); // says why there are several sections
  const byCurrency = [...groupBy(views, ({ balance }) => balance.currency)].sort(([a], [b]) => (a < b ? -1 : 1));
  for (const [currency, members] of byCurrency) {
    const parent = section("report-currency", (isConverted ? "All currencies · in " : "") + currencyText(currency));
    reportBody.append(parent);
    fillSection(parent, members.map((view) => seriesOf(view, periods)), periods, interval);
  }
  if (note && isConverted) reportBody.append(note);
}

function fillSection(parent: HTMLElement, series: BalanceSeries[], periods: Period[], interval: Interval) {
  const summary = el("table", "statement stack-table movement-summary");
  fillTable(summary,
    [["Balance"], ["Opening", "num"], ["Closing", "num"], ["Change", "num"], ["Lowest", "num"], ["Highest", "num"], ["Transactions", "num"]],
    series.map(summaryRow));
  parent.append(scrollable(summary), ...series.flatMap(({ view }) => projectionText(view)));

  const knownCount = Math.max(...series.map(({ points, projected }) => Math.max(points.length, projected.length)));
  if (!knownCount) {
    parent.append(el("p", "group-empty", NOTHING_KNOWN));
    return;
  }
  parent.append(...legendOf(series));
  const names = `${series.map(({ name }) => name).join(", ")} in ${series[0].currency}`;
  const span = periods.length ? ` from ${fmtDay(periods[0].date)} to ${fmtDay(periods[periods.length - 1].end_date)}` : "";
  addChart(parent, { interval, periods, series, label: [names + span, ...series.flatMap(projectedLabel)].join("; ") });
  parent.append(manyPointsTable(series, periods.slice(0, knownCount), interval));
}

function summaryRow({ view, className }: BalanceSeries) {
  const { balance, low, high, count } = view;
  const name = el("span", "lc-name");
  name.append(swatch(className), el("span", "", balance.name));
  const notes = [typeText(view), balance.kind === "liability" && "amounts are the debt", balance.hidden && "hidden"].filter(Boolean);
  const nameCell = el("td", "details");
  nameCell.append(name, el("span", "muted note-line", notes.join(" · ")));

  const convertedCell = (amountOf: (movement: BalanceMovementReport) => string) => {
    const amounts = el("div", "", fmtSigned(amountOf(view)));
    amounts.append(...ownAmount(view, amountOf));
    const amountTd = el("td", "num");
    amountTd.append(amounts);
    return amountTd;
  };
  const row = el("tr");
  row.append(
    nameCell,
    convertedCell((movement) => movement.opening_amount),
    convertedCell((movement) => movement.closing_amount),
    cell(changeText(view), `num ${netClass(view.net)}`.trim()),
    cell(`${fmtSigned(low.amount)} (${fmtDay(low.date, false)})`, "num"),
    cell(`${fmtSigned(high.amount)} (${fmtDay(high.date, false)})`, "num"),
    cell(String(count), "num"),
  );
  return row;
}

// The amount of every balance at the end of each period.
function manyPointsTable(series: ChartSeries[], periods: Period[], interval: Interval) {
  const columns = series.flatMap(({ name, projected }): Column[] => (projected.length ? [[name, "num"], [`${name} (projected)`, "num"]] : [[name, "num"]]));
  return pointsTable([[intervalTitle(interval)], ...columns], periods.map((period, i) => {
    const row = el("tr");
    row.append(cell(periodText(period, interval), "time"),
      ...series.flatMap(({ points, projected }) => (projected.length ? [amountCell(points[i]), amountCell(projected[i])] : [amountCell(points[i])])));
    return row;
  }));
}
