// Date ranges: the presets, and the one transaction lists open on.
import { dayOrEmpty, toDay } from "./dates";

/** YYYY-MM-DD bounds, inclusive; "" = no bound. */
export interface DateRange {
  from: string;
  to: string;
}

/** The range of a preset button (data-preset); any other name = all time. */
export function presetRange(name: string | undefined, now = new Date()): DateRange {
  const year = now.getFullYear(), month = now.getMonth();
  const days = (first: Date, last: Date) => ({ from: toDay(first), to: toDay(last) });
  switch (name) {
    case "this-month": return days(new Date(year, month, 1), new Date(year, month + 1, 0));
    case "last-month": return days(new Date(year, month - 1, 1), new Date(year, month, 0));
    case "this-year": return days(new Date(year, 0, 1), new Date(year, 11, 31));
    default: return { from: "", to: "" };
  }
}

/** The range in a URL query (?from=YYYY-MM-DD&to=YYYY-MM-DD). */
export const queryRange = (query: URLSearchParams): DateRange => ({ from: dayOrEmpty(query.get("from")), to: dayOrEmpty(query.get("to")) });

// ---- Default date filter (issue #183) ------------------------------------
// Transaction lists (/transactions and /balances/<uid>) open on the current
// month. When the user applies a date filter (including Clear = all time),
// that choice is remembered for 24 hours in this browser and used by every
// transaction list whose URL names no range. A range in the URL always wins.
const STORAGE_KEY = "expensetrackr.dateFilter";
const REMEMBERED_MS = 24 * 60 * 60 * 1000;

function rememberedRange(): DateRange | null {
  try {
    const saved = JSON.parse(localStorage.getItem(STORAGE_KEY) || "null");
    if (!saved || typeof saved.at !== "number" || Date.now() - saved.at > REMEMBERED_MS || saved.at > Date.now()) return null;
    return { from: dayOrEmpty(saved.from), to: dayOrEmpty(saved.to) };
  } catch (_) { return null; }
}

/**
 * The date range a transaction list should show for this URL query: the URL's
 * own range, else the remembered choice, else this month.
 */
export function listRange(query: URLSearchParams): DateRange {
  if (query.has("from") || query.has("to")) return queryRange(query);
  return rememberedRange() || presetRange("this-month");
}

/** Remembers a date range the user applied (empty strings = no bound). */
export function rememberRange(from: string, to: string): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ from: dayOrEmpty(from), to: dayOrEmpty(to), at: Date.now() }));
  } catch (_) { /* storage unavailable: the URL still carries the range */ }
}
