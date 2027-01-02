// Date and time are separate fields (issue #163): a date picker and an
// hour:minute time; seconds and milliseconds are always saved as 0.
import { fmtDate, fmtDateTime, fmtTime, parseDayTime, toDay, toRFC3339, toTime } from "../../../lib/dates";
import { $, $input } from "../../../lib/dom";
import { page } from "./fields";

export const dayInput = $input("#spent_date");
export const timeInput = $input("#spent_time");

/** The entered instant, or null while it is incomplete. */
export const enteredTime = (): Date | null => parseDayTime(dayInput.value, timeInput.value);

/**
 * What the form submits: the entered wall-clock time in the device's time
 * zone, with the device's offset for that date (DST-aware).
 */
export function spentAtValue(): string {
  const entered = enteredTime();
  return entered ? toRFC3339(entered) : "";
}

export function setSpentAt(date: Date): void {
  const isValid = !isNaN(date.getTime());
  dayInput.value = isValid ? toDay(date) : "";
  timeInput.value = isValid ? toTime(date) : "";
}

// Shows the date as "DD MMM YYYY" and the time as "HH:mm" (or "h:mm AM/PM" on
// a 12-hour device, issue #234) over the native inputs, whose own text follows
// the browser locale (issue #163).
function showPickerText() {
  const time = timeInput.value;
  const texts = [
    [dayInput, fmtDate(parseDayTime(dayInput.value, "00:00"))],
    [timeInput, /^\d{2}:\d{2}/.test(time) ? fmtTime(time.slice(0, 5)) : ""],
  ] as const;
  for (const [input, text] of texts) {
    const field = input.parentElement!;
    $(".picker-text", field).textContent = text;
    field.classList.toggle("has-value", !!text);
  }
}

/** Shows what is entered, and what will be saved. */
export function showSpentAt(): void {
  showPickerText();
  const entered = fmtDateTime(enteredTime()), saved = fmtDateTime(page.editing?.spent_at);
  $("#spent-at-preview").textContent = entered
    ? `Will be saved as ${entered}${saved && saved !== entered ? ` (was ${saved})` : ""}`
    : "Enter a date and time";
}

// Desktop: the main pointer is a mouse or trackpad. Same query as the
// .picker-field rules in style.css.
const desktop = window.matchMedia("(pointer: fine)");
for (const input of [dayInput, timeInput]) {
  // Tapping anywhere on the field opens the picker (where supported), on the
  // date currently entered. With a mouse the value is typed instead: no picker
  // on click, and not from the browser's shortcuts either (style.css hides its
  // icon).
  input.addEventListener("click", () => {
    if (desktop.matches) return;
    try { input.showPicker(); } catch (_) { /* not supported */ }
  });
  input.addEventListener("keydown", (ev) => {
    const opensPicker = ev.key === " " || ev.key === "F4" || (ev.altKey && (ev.key === "ArrowDown" || ev.key === "ArrowUp"));
    if (desktop.matches && opensPicker) ev.preventDefault();
  });
}
