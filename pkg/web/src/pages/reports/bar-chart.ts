// Horizontal bar charts (plain DOM; bar widths set through el.style, which the
// Content Security Policy allows).
import { isNegative } from "../../lib/decimal";
import { el, withAttributes } from "../../lib/dom";
import { fmtChange, fmtSigned } from "../../lib/format";

/** The size of an exact amount, as a number: only for drawing. */
export const magnitude = (amount: string): number => Math.abs(Number(amount)) || 0;

/** A CSS width; one that is not 0 stays visible. */
export const barWidth = (percent: number): string => (percent > 0 && percent < 0.5 ? 0.5 : percent) + "%";

export function emptyChart(label: string, className = ""): HTMLElement {
  return withAttributes(el("div", `bar-chart ${className}`.trim()), { role: "list", "aria-label": label });
}

/** A row of a chart: its label, the track for bars and the place for the value. */
export function barRow(name: string, sub?: string) {
  const row = withAttributes(el("div", "bar-row"), { role: "listitem" });
  const label = el("div", "bar-label"), track = el("div", "bar-track"), value = el("div", "bar-value");
  label.append(el("span", "bar-name", name));
  if (sub) label.append(el("span", "bar-sub muted", sub));
  row.append(label, track, value);
  return { row, track, value };
}

/** One bar: amount is a decimal string (null = unavailable), className a .bar-* class. */
export interface Bar {
  label: string;
  sub?: string;
  amount: string | null;
  className: string;
  note?: string;
}

/**
 * Bars sized against the largest amount. A negative one (overdrawn account,
 * card in credit, loss) is drawn hatched. showPlus: gains get a "+".
 */
export function barChart(label: string, bars: Bar[], { showPlus = false } = {}): HTMLElement {
  const chart = emptyChart(label);
  const largest = Math.max(0, ...bars.map((bar) => magnitude(bar.amount ?? "0")));
  for (const bar of bars) {
    const { row, track, value } = barRow(bar.label, bar.sub);
    if (bar.amount === null) {
      track.classList.add("bar-unknown");
      value.append(el("span", "bar-amount", "—"));
    } else {
      const fill = el("div", `bar-fill ${bar.className}${isNegative(bar.amount) ? " bar-neg" : ""}`);
      fill.style.width = barWidth(largest > 0 ? (magnitude(bar.amount) / largest) * 100 : 0);
      track.append(fill);
      value.append(el("span", "bar-amount", (showPlus ? fmtChange : fmtSigned)(bar.amount)));
    }
    if (bar.note) value.append(el("span", "bar-note muted", bar.note));
    row.title = `${bar.label}${bar.sub ? ` (${bar.sub})` : ""}: ${bar.amount ?? "—"}${bar.note ? ` · ${bar.note}` : ""}`;
    chart.append(row);
  }
  return chart;
}
