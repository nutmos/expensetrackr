// Line charts of balances over time: SVG built with the DOM (so the CSP needs
// no inline styles) with a crosshair and tooltip.
import type { BalanceKind, BalanceMovementReport, ReportMovementPoint, ReportProjectedPoint } from "../../api";
import { MONTHS, fmtDay } from "../../lib/dates";
import { isZero } from "../../lib/decimal";
import { el, svgEl } from "../../lib/dom";
import { countOf, fmtAmount, fmtSigned } from "../../lib/format";
import { amountName } from "../statement";

export type Interval = BalanceMovementReport["interval"];
export type Period = Pick<ReportMovementPoint, "date" | "end_date">;

/** One line of a chart; points match the chart's periods (null = a gap). */
export interface ChartSeries {
  name: string;
  currency: string;
  kind: BalanceKind;
  className: string;
  /** Fills the area between the line and zero. */
  area?: boolean;
  points: (ReportMovementPoint | null)[]; // may stop before the last period
  projected: (ReportProjectedPoint | null)[]; // drawn dashed; empty without planned transactions
}

export interface ChartSpec {
  interval: Interval;
  periods: Period[];
  series: ChartSeries[];
  label: string;
}

/** The label of one point: its day, week or month. */
export function periodText({ date, end_date }: Period, interval: Interval): string {
  if (interval === "day" || date === end_date) return fmtDay(date);
  if (interval === "month" && date.endsWith("-01")) {
    const [year, month] = date.split("-").map(Number);
    const lastDay = new Date(year, month, 0).getDate();
    if (Number(end_date.slice(8)) === lastDay) return `${MONTHS[month - 1]} ${year}`;
  }
  const sameYear = date.slice(0, 4) === end_date.slice(0, 4);
  return `${fmtDay(date, !sameYear)} – ${fmtDay(end_date)}`;
}

export function swatch(className: string): HTMLElement {
  const element = el("span", "lc-swatch " + className);
  element.setAttribute("aria-hidden", "true");
  return element;
}

// ---- Charts on the page ----------------------------------------------------
// They are redrawn when their box changes width.

let charts: { box: HTMLElement; spec: ChartSpec; width: number }[] = [];
const resizes = window.ResizeObserver && new ResizeObserver((entries, observer) => {
  for (const { target } of entries) {
    const chart = charts.find(({ box }) => box === target);
    if (!chart || !chart.box.isConnected) observer.unobserve(target);
    else if (Math.abs(chart.box.clientWidth - chart.width) >= 4) draw(chart);
  }
});

/** Forgets the charts of the report shown before. */
export function forgetCharts(): void {
  charts = [];
  resizes?.disconnect();
}

/** Appends a chart to parent, which is on the page: the chart is as wide as it. */
export function addChart(parent: HTMLElement, spec: ChartSpec): void {
  const box = el("div", "line-chart");
  parent.append(box);
  const chart = { box, spec, width: 0 };
  charts.push(chart);
  draw(chart);
  resizes?.observe(box);
}

function draw(chart: { box: HTMLElement; spec: ChartSpec; width: number }) {
  chart.width = chart.box.clientWidth;
  drawChart(chart.box, chart.spec);
}

// ---- Scales ----------------------------------------------------------------

type Point = [x: number, y: number];

interface Axis {
  ticks: number[];
  min: number;
  max: number;
  step: number;
}

// About targetCount "nice" tick values (1, 2 or 5 × 10^k apart) covering [low, high].
function niceTicks(low: number, high: number, targetCount: number): Axis {
  if (low === high) {
    const margin = Math.abs(low) / 10 || 1;
    low -= margin;
    high += margin;
  }
  const exactStep = (high - low) / targetCount;
  const power = Math.pow(10, Math.floor(Math.log10(exactStep)));
  const step = [1, 2, 5, 10].map((multiple) => multiple * power).find((nice) => nice >= exactStep) || 10 * power;
  const min = Math.floor(low / step) * step, max = Math.ceil(high / step) * step;
  const ticks: number[] = [];
  for (let value = min; value <= max + step / 2; value += step) ticks.push(Math.round(value / step) * step);
  return { ticks, min, max, step };
}

// The amounts' range. Zero is in it, unless the line would become hard to
// read: all the amounts are in the upper half of the way up from it.
function amountAxis(values: number[], tickCount: number) {
  const low = values.length ? Math.min(...values) : 0, high = values.length ? Math.max(...values) : 0;
  return low > 0 && low > high * 0.5 ? niceTicks(low, high, tickCount) : niceTicks(Math.min(low, 0), Math.max(high, 0), tickCount);
}

// Compact axis labels: 1,250 · 12.5K · 3.2M.
function axisText(value: number, step: number) {
  const size = Math.abs(value);
  const format = (scaled: number, decimals: number) => new Intl.NumberFormat(undefined, { maximumFractionDigits: decimals }).format(scaled);
  const sign = value < 0 ? "−" : "";
  if (size >= 1e9) return sign + format(size / 1e9, step < 1e9 ? 2 : 0) + "B";
  if (size >= 1e6) return sign + format(size / 1e6, step < 1e6 ? 2 : 0) + "M";
  if (size >= 1e4) return sign + format(size / 1e3, step < 1e3 ? 1 : 0) + "K";
  return sign + format(size, step < 1 ? 2 : 0);
}

const amountsOf = (points: ({ amount: string } | null)[]) => points.map((point) => (point ? Number(point.amount) || 0 : null));
const isNumber = (value: number | null): value is number => value !== null;

/** Where things are in a chart of a given width. */
function layoutOf({ periods, series }: ChartSpec, boxWidth: number) {
  const width = Math.max(280, boxWidth || 640), height = width < 500 ? 220 : 280;
  // Up to four lines are also named at their right end.
  const namesEnds = series.length > 1 && series.length <= 4;
  const margin = { top: 12, right: namesEnds ? Math.min(120, Math.round(width * 0.24)) : 16, bottom: 28, left: 58 };
  const plotWidth = width - margin.left - margin.right, plotHeight = height - margin.top - margin.bottom;
  const recorded = series.map(({ points }) => amountsOf(points));
  const projected = series.map((line) => amountsOf(line.projected));
  const axis = amountAxis([...recorded, ...projected].flat().filter(isNumber), width < 500 ? 4 : 5);
  const lastPeriod = periods.length - 1;
  return {
    width, height, namesEnds, margin, plotWidth, plotHeight, recorded, projected, axis,
    xAt: (i: number) => margin.left + (lastPeriod === 0 ? plotWidth / 2 : (i / lastPeriod) * plotWidth),
    yAt: (amount: number) => margin.top + plotHeight - ((amount - axis.min) / (axis.max - axis.min || 1)) * plotHeight,
    /** The period nearest to an x. */
    periodAt: (x: number) => (lastPeriod === 0 ? 0 : Math.round(((x - margin.left) / plotWidth) * lastPeriod)),
    /** Markers only when they don't crowd. */
    showsDots: lastPeriod === 0 || plotWidth / lastPeriod >= 14,
  };
}
type Layout = ReturnType<typeof layoutOf>;

// ---- Drawing ---------------------------------------------------------------

// A point's amount is the balance (the debt of a liability) at the end of its period.
function drawChart(box: HTMLElement, spec: ChartSpec) {
  const layout = layoutOf(spec, box.clientWidth);
  const { width, height } = layout;
  const svg = svgEl("svg", { width, height, viewBox: `0 0 ${width} ${height}`, role: "img", "aria-label": spec.label });
  svg.append(...amountGrid(layout), ...periodLabels(spec, layout));
  const lineEnds: LineEnd[] = [];
  spec.series.forEach((line, i) => {
    const { shapes, end } = drawLine(line, layout, i);
    svg.append(...shapes);
    if (end) lineEnds.push({ x: end[0], y: end[1], labelY: 0, name: line.name });
  });
  if (layout.namesEnds) svg.append(...endLabels(lineEnds, layout));
  box.replaceChildren(svg);
  addTooltip(box, svg, spec, layout);
}

function amountGrid({ axis, margin, width, yAt }: Layout) {
  return axis.ticks.flatMap((tick) => [
    svgEl("line", { x1: margin.left, x2: width - margin.right, y1: yAt(tick), y2: yAt(tick), class: tick === 0 ? "lc-zero" : "lc-grid" }),
    svgEl("text", { x: margin.left - 8, y: yAt(tick), class: "lc-axis", "text-anchor": "end", "dominant-baseline": "middle" }, axisText(tick, axis.step)),
  ]);
}

// Up to ~width/90 of them, evenly spread, never overlapping.
function periodLabels({ interval, periods }: ChartSpec, { width, height, margin, plotWidth, xAt }: Layout) {
  const every = Math.max(1, Math.ceil(periods.length / Math.max(2, Math.floor(plotWidth / 72))));
  const labels: SVGElement[] = [];
  for (let i = 0; i < periods.length; i += every) {
    const { date } = periods[i], x = xAt(i);
    const atEdge = x < margin.left + 24 ? "start" : x > width - margin.right - 24 ? "end" : "middle";
    const text = interval === "month" ? `${MONTHS[Number(date.slice(5, 7)) - 1]} ${date.slice(2, 4)}` : fmtDay(date, false);
    labels.push(svgEl("text", { x, y: height - 8, class: "lc-axis", "text-anchor": periods.length === 1 ? "middle" : atEdge }, text));
  }
  return labels;
}

const coordinate = ([x, y]: Point) => `${x.toFixed(1)},${y.toFixed(1)}`;

// One line: its projection under the recorded line, and where it ends.
function drawLine({ className, area, points }: ChartSeries, { recorded, projected, axis, xAt, yAt, showsDots }: Layout, seriesIndex: number) {
  const place = (amounts: (number | null)[]) => amounts.map((amount, i): Point | null => (amount === null ? null : [xAt(i), yAt(amount)]));
  const present = (places: (Point | null)[]) => places.filter((point) => point !== null);
  const dots = (places: Point[], dotClass: string) => (showsDots
    ? places.map(([cx, cy]) => svgEl("circle", { cx, cy, r: 3, class: `${dotClass} ${className}` })) : []);

  const shapes: SVGElement[] = [];
  const places = place(recorded[seriesIndex]), known = present(places);
  const planned = present(place(projected[seriesIndex]));
  if (planned.length) {
    // The projection starts at the recorded amount of its first period, so a
    // plan due in it shows as a step there.
    const start = places[projected[seriesIndex].findIndex(isNumber)];
    const path = "M" + [...(start ? [start] : []), ...planned].map(coordinate).join("L");
    shapes.push(svgEl("path", { d: path, class: "lc-line lc-projected " + className }), ...dots(planned, "lc-dot lc-projected"));
  }
  if (known.length) {
    // A gap (no point for a period) breaks the line.
    const path = places.map((point, i) => (point ? (places[i - 1] ? "L" : "M") + coordinate(point) : "")).join("");
    // The fill shows the size of the amount, so only from a zero on the axis (issue #320).
    if (area && axis.min <= 0 && axis.max >= 0 && known.length > 1 && known.length === points.length) {
      const [firstX] = known[0], [lastX] = known[known.length - 1];
      shapes.push(svgEl("path", { d: `${path}L${coordinate([lastX, yAt(0)])}L${coordinate([firstX, yAt(0)])}Z`, class: "lc-area " + className }));
    }
    shapes.push(svgEl("path", { d: path, class: "lc-line " + className }), ...dots(known, "lc-dot"));
  }
  return { shapes, end: planned.at(-1) || known.at(-1) };
}

/** The right end of a line and the height its name goes at. */
interface LineEnd {
  x: number;
  y: number;
  labelY: number;
  name: string;
}

// The names in the order of their line ends, stacked at least a line apart.
function endLabels(lineEnds: LineEnd[], { margin, plotHeight }: Layout) {
  const gap = 13, top = margin.top + 5, bottom = margin.top + plotHeight - 5;
  const ends = [...lineEnds].sort((a, b) => a.y - b.y);
  ends.forEach((end, i) => { end.labelY = Math.max(end.y, i ? ends[i - 1].labelY + gap : top); });
  for (let i = ends.length - 1; i >= 0; i--) {
    ends[i].labelY = Math.min(ends[i].labelY, i < ends.length - 1 ? ends[i + 1].labelY - gap : bottom);
  }
  const maxLength = Math.max(4, Math.floor((margin.right - 10) / 6.5));
  return ends.map(({ x, labelY, name }) => {
    const text = name.length > maxLength ? name.slice(0, maxLength - 1) + "…" : name;
    const label = svgEl("text", { x: x + 8, y: labelY, class: "lc-end", "dominant-baseline": "middle" }, text);
    if (text !== name) label.append(svgEl("title", {}, name));
    return label;
  });
}

// ---- Tooltip ---------------------------------------------------------------

// Hover / touch: a crosshair on the nearest period and a tooltip.
function addTooltip(box: HTMLElement, svg: SVGSVGElement, spec: ChartSpec, layout: Layout) {
  const { series, periods, interval } = spec;
  const { width, margin, plotWidth, plotHeight, recorded, projected, xAt, yAt } = layout;
  const bottom = margin.top + plotHeight;
  const crosshair = svgEl("line", { y1: margin.top, y2: bottom, class: "lc-cross", visibility: "hidden" });
  const focusDots = series.map(({ className }) => svgEl("circle", { r: 5, class: "lc-focus " + className, visibility: "hidden" }));
  const hoverArea = svgEl("rect", { x: margin.left - 6, y: margin.top, width: plotWidth + 12, height: plotHeight, class: "lc-hit" });
  svg.append(crosshair, ...focusDots, hoverArea);
  const tooltip = el("div", "lc-tip");
  tooltip.hidden = true;
  box.append(tooltip);
  const lastIndex = Math.max(...series.map((line) => Math.max(line.points.length, line.projected.length))) - 1; // the last period with a point

  // Puts the crosshair and a dot per line on period i; returns the highest dot's y.
  function focusPeriod(i: number) {
    const x = String(xAt(i));
    crosshair.setAttribute("x1", x);
    crosshair.setAttribute("x2", x);
    crosshair.setAttribute("visibility", "visible");
    let highestY = bottom;
    focusDots.forEach((dot, seriesIndex) => {
      const amount = recorded[seriesIndex][i] ?? projected[seriesIndex][i];
      dot.setAttribute("visibility", amount == null ? "hidden" : "visible");
      if (amount == null) return;
      dot.setAttribute("cx", x);
      dot.setAttribute("cy", String(yAt(amount)));
      highestY = Math.min(highestY, yAt(amount));
    });
    return highestY;
  }

  function show(ev: PointerEvent) {
    if (lastIndex < 0) return;
    const svgBox = svg.getBoundingClientRect();
    const scale = svgBox.width / width;
    const i = Math.max(0, Math.min(lastIndex, layout.periodAt((ev.clientX - svgBox.left) / scale)));
    const highestY = focusPeriod(i);
    tooltip.replaceChildren(el("div", "lc-tip-when", periodText(periods[i], interval)),
      ...(series.length === 1 ? amountDetails(series[0], i) : amountRows(spec, layout, i)));
    tooltip.hidden = false;
    // Right of the crosshair, or left of it when there is no room.
    const x = xAt(i) * scale, fitsRight = x + 12 + tooltip.offsetWidth <= svgBox.width;
    tooltip.style.left = Math.max(0, fitsRight ? x + 12 : x - tooltip.offsetWidth - 12) + "px";
    tooltip.style.top = Math.max(0, highestY * scale - tooltip.offsetHeight - 8) + "px";
  }
  function hide() {
    tooltip.hidden = true;
    for (const shape of [crosshair, ...focusDots]) shape.setAttribute("visibility", "hidden");
  }
  hoverArea.addEventListener("pointermove", show);
  hoverArea.addEventListener("pointerdown", show);
  hoverArea.addEventListener("pointerleave", hide);
}

// A projected amount is shown where it differs from the recorded one.
function planAt({ projected, points }: ChartSeries, i: number) {
  const plan = projected[i];
  return plan && plan.amount !== points[i]?.amount ? plan : null;
}

// The tooltip of a chart with one line.
function amountDetails(line: ChartSeries, i: number) {
  const point = line.points[i], plan = planAt(line, i), name = amountName(line.kind);
  const details: HTMLElement[] = [];
  if (point) {
    const moves = [
      !isZero(point.money_in) && `In ${fmtAmount(point.money_in)}`,
      !isZero(point.money_out) && `Out ${fmtAmount(point.money_out)}`,
      countOf(point.count, "transaction"),
    ].filter(Boolean);
    details.push(el("div", "lc-tip-amt", `${name} ${fmtSigned(point.amount)} ${line.currency}`), el("div", "muted", moves.join(" · ")));
  }
  if (plan) {
    details.push(el("div", "lc-tip-amt", `Projected ${name.toLowerCase()} ${fmtSigned(plan.amount)} ${line.currency}`));
    if (plan.count) details.push(el("div", "muted", `${plan.count} planned`));
  }
  return details;
}

// The tooltip of a chart with several lines: a row each, highest first, like
// the lines.
function amountRows({ series }: ChartSpec, { recorded, projected }: Layout, i: number) {
  return series.flatMap((line, seriesIndex) => [
    { line, point: line.points[i], amount: recorded[seriesIndex][i], isPlan: false },
    { line, point: planAt(line, i), amount: projected[seriesIndex][i], isPlan: true },
  ]).flatMap(({ line, point, amount, isPlan }) => (point && amount != null ? [{ line, point, amount, isPlan }] : []))
    .sort((a, b) => b.amount - a.amount)
    .map(({ line, point, isPlan }) => {
      const what = [isPlan && "projected", line.kind === "liability" && "debt"].filter(Boolean).join(" ");
      const row = el("div", "lc-tip-row");
      row.append(swatch(line.className + (isPlan ? " lc-projected" : "")), el("span", "lc-tip-name", line.name + (what ? ` (${what})` : "")),
        el("span", "lc-tip-amt", `${fmtSigned(point.amount)} ${line.currency}`));
      return row;
    });
}
