// The Planned switch (docs/planned-transactions.md) is offered when the date
// and time are later than now, and always for a transaction that is planned
// already.
import { fmtDateTime, toDay } from "../../../lib/dates";
import { $, $input } from "../../../lib/dom";
import { isServerRecorded } from "../../../lib/labels";
import { TYPES } from "../types";
import { currentType, page } from "./fields";
import { dayInput, enteredTime } from "./spent-at";

export const plannedBox = $input("#planned");
export const autoPostRadio = $input("#auto_post");
export const manualPostRadio = $input("#manual_post");

let chosen: boolean | null = null; // by the user, or null
let wasLost = false; // it was on until the date moved out of the future
// How the entered time compares with now; kept while it is half typed.
let isLater = false, isAfterToday = false;

export function resetPlanned(): void {
  chosen = null;
  wasLost = isLater = isAfterToday = false;
  plannedBox.checked = false;
  autoPostRadio.checked = true;
}

/** The user switched it. */
export function choosePlanned(): void {
  chosen = plannedBox.checked;
  showPlanned();
}

/**
 * Shows, hides and sets the switch after a change of date or type. A new
 * transaction dated after today is planned until the user says otherwise; an
 * edited one keeps its status until then.
 */
export function updatePlanned(): void {
  const entered = enteredTime();
  if (entered && !dayInput.value.startsWith("0")) { // "0202-…": the year is being typed
    isLater = entered.getTime() > Date.now();
    isAfterToday = dayInput.value > toDay(new Date());
  }
  const { editing } = page;
  const wasPlanned = editing?.status === "planned";
  const isOffered = !isServerRecorded(currentType()) && (wasPlanned || isLater);
  wasLost = !isOffered && (wasLost || plannedBox.checked);
  plannedBox.checked = isOffered && (chosen ?? (editing ? wasPlanned : isAfterToday));
  $("#planned-field").hidden = !isOffered;
  showPlanned();
}

/** What goes with the switch: the choice for the date, and the notes. */
export function showPlanned(): void {
  $("#planned-choice").hidden = !plannedBox.checked;
  $("#fx-planned").hidden = !plannedBox.checked;
  // When the balances move, then how.
  const text = [whenText(), TYPES[currentType()].effect].filter(Boolean).join(" ");
  const note = $("#auto-adjust-note"); // a live region: don't repeat the same text
  if (note.textContent !== text) note.textContent = text;
}

function whenText() {
  const { editing } = page;
  if (plannedBox.checked) return plannedText() + (editing?.status === "posted" ? " Saving reverses what it already did to them." : "");
  if (editing?.status === "planned") return "No longer planned: the balances move when you save.";
  if (wasLost) return `Not planned, because the date is no longer in the future: ${editing ? "it stays recorded." : "the balances move when you save."}`;
  if (!editing && isLater) return "Not planned: the balances move when you save, although the date is still to come.";
  return "";
}

function plannedText() {
  if (!autoPostRadio.checked) return "Planned: the balances move once you confirm it, not when you save.";
  if (!isLater) return "Planned: its date has passed, so the balances move shortly after you save.";
  return `Planned: the balances move on ${fmtDateTime(enteredTime()) || "that date"}, not when you save.`;
}
