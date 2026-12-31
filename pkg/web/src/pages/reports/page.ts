// The area below a report's form, and loading reports into it.
import { loadCurrencies } from "../../lib/currencies";
import { $, $button, el } from "../../lib/dom";
import { getJSON, networkError, refusal, requestTracker } from "../../lib/request";

export const reportBody = $("#report-body");
export const exportBtn = $button("#rb-export");
const statusEl = $("#report-status");

/** Ignores the answers of a report page that was left. */
export const visits = requestTracker();

export function setStatus(text: string): void { statusEl.textContent = text; }
/** Shows only this text, e.g. "Loading…". */
export function showStatus(text: string): void {
  setStatus(text);
  reportBody.replaceChildren();
}
export const clearPage = (): void => showStatus("");

/** A fetched report, or why it could not be loaded. */
export type Loaded<T> = { body: T; error?: undefined } | { body?: undefined; error: string };

/** GETs a report without touching the page. */
export async function getReport<T>(url: string): Promise<Loaded<T>> {
  try {
    const { res, body } = await getJSON<T>(url);
    return res.ok ? { body } : { error: refusal(body, `Error ${res.status}`) };
  } catch (err) {
    return { error: networkError(err) };
  }
}

/** Loads a report for the page: null if it failed (the page says why) or is not wanted any more. */
export async function loadReport<T>(url: string): Promise<T | null> {
  const isCurrent = visits.begin();
  await loadCurrencies(); // for the flags
  if (!isCurrent()) return null;
  showStatus("Loading…");
  const { body, error } = await getReport<T>(url);
  if (!isCurrent()) return null;
  showStatus(error ?? "");
  return body ?? null;
}

// ---- Parts of reports ------------------------------------------------------

export const section = (className: string, heading: string): HTMLElement => {
  const element = el("section", className);
  element.append(el("h3", "report-cur", heading));
  return element;
};

/** A heading with the period under it. */
export function statementHead(heading: string, period: HTMLElement): HTMLElement {
  const head = el("div", "report-statement-head");
  head.append(el("h3", "report-cur", heading), period);
  return head;
}

export const smallNote = (text: string, className = ""): HTMLElement => el("p", `muted small ${className}`.trim(), text);
