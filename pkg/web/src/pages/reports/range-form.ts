// The date range form of a report: From, To and the preset buttons. The range
// lives in the URL (?from=YYYY-MM-DD&to=YYYY-MM-DD, or ?all=1), so it survives
// reloads and can be bookmarked. No range in the URL = this month.
import { presetRange, queryRange } from "../../lib/date-range";
import type { DateRange } from "../../lib/date-range";
import { fmtDay } from "../../lib/dates";
import { $form, $input, el, withAttributes } from "../../lib/dom";
import { replaceQuery } from "../../lib/router";
import { clearPage, exportBtn, visits } from "./page";

export function rangeText(from: string, to: string): string {
  if (from && to) return from === to ? fmtDay(from) : `${fmtDay(from)} to ${fmtDay(to)}`;
  if (from) return `since ${fmtDay(from)}`;
  if (to) return `until ${fmtDay(to)}`;
  return "all time";
}

/**
 * Submits the form as soon as the input changes, like on the transactions
 * list; there is no Show button (issue #328).
 */
export function submitOnChange(input: HTMLInputElement | HTMLSelectElement): void {
  const submit = () => input.form?.requestSubmit();
  input.addEventListener("change", submit);
  if (input instanceof HTMLSelectElement) return;
  // With no submit button, Enter does nothing by itself in most of the forms.
  input.addEventListener("keydown", (ev) => {
    if (ev.key !== "Enter") return;
    ev.preventDefault();
    submit();
  });
}

export function clearRangeError(): void {
  document.querySelectorAll("#view-reports .range-error").forEach((message) => message.remove());
  document.querySelectorAll("#view-reports input.invalid").forEach((input) => {
    input.classList.remove("invalid");
    input.removeAttribute("aria-invalid");
  });
}

// A range that ends before it starts: say so by the date fields and drop the
// report, which is of another range (issue #324).
function showRangeError(toInput: HTMLInputElement) {
  clearRangeError();
  visits.cancel(); // a report still loading is not of this range either
  clearPage();
  exportBtn.disabled = true;
  toInput.classList.add("invalid");
  toInput.setAttribute("aria-invalid", "true");
  const message = withAttributes(el("p", "err range-error", "“To” must not be earlier than “From”."), { role: "alert" });
  toInput.form?.append(message);
}

export interface RangeFormOptions {
  /** Shows the report of the range in the form. */
  load: () => Promise<void>;
  /** The rest of the query, e.g. the chosen balances. */
  query?: () => Record<string, string>;
  /** Whether there is anything to report on; until then the form does nothing. */
  isReady?: () => boolean;
}

/** Sets up #<id>-filter-form with #<id>-from and #<id>-to. */
export function rangeForm(id: "r" | "rb" | "rm", { load, query = () => ({}), isReady = () => true }: RangeFormOptions) {
  const form = $form(`#${id}-filter-form`), fromInput = $input(`#${id}-from`), toInput = $input(`#${id}-to`);
  const presetBtns = [...form.querySelectorAll<HTMLElement>("[data-preset]")];

  const range = (): DateRange => ({ from: fromInput.value, to: toInput.value });
  const setRange = ({ from, to }: DateRange) => {
    fromInput.value = from;
    toInput.value = to;
  };

  function saveQuery() {
    clearRangeError();
    const { from, to } = range();
    replaceQuery(new URLSearchParams({
      ...query(), ...(from ? { from } : {}), ...(to ? { to } : {}), ...(!from && !to ? { all: "1" } : {}),
    }));
  }

  // Marks the preset button (This month, …) that matches the dates.
  function markPreset() {
    const { from, to } = range();
    for (const presetBtn of presetBtns) {
      const preset = presetRange(presetBtn.dataset.preset);
      presetBtn.setAttribute("aria-pressed", String(preset.from === from && preset.to === to));
    }
  }

  function apply() {
    saveQuery();
    markPreset();
    return load();
  }

  function applyIfValid() {
    const { from, to } = range();
    if (from && to && from > to) {
      showRangeError(toInput);
      return undefined;
    }
    return apply();
  }

  form.addEventListener("submit", (ev) => { ev.preventDefault(); if (isReady()) applyIfValid(); });
  for (const presetBtn of presetBtns) {
    presetBtn.addEventListener("click", () => {
      if (!isReady()) return;
      setRange(presetRange(presetBtn.dataset.preset));
      apply();
    });
  }
  submitOnChange(fromInput);
  submitOnChange(toInput);

  return {
    range,
    /** Puts the URL's range into the form. */
    setFromURL(urlQuery: URLSearchParams) {
      const { from, to } = queryRange(urlQuery);
      setRange(from || to || urlQuery.get("all") === "1" ? { from, to } : presetRange("this-month"));
    },
    /** Keeps the form in the URL, whether or not the range is valid. */
    saveQuery,
    /** Shows the report, or that the range is invalid; keeps the URL in step. */
    applyIfValid,
  };
}
