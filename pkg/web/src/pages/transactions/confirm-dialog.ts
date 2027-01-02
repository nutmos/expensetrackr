// Confirming a planned transaction, from the list or its edit page. The
// dialog asks for the day it happened, then POST .../confirm posts it. A
// refusal is shown in the dialog, which stays open for another try.
import type { Transaction, VersionedReply } from "../../api";
import { fmtDateTime, parseDayTime, toDay, toRFC3339, toTime } from "../../lib/dates";
import { $, $button, $form, $input } from "../../lib/dom";
import { fmtAmount } from "../../lib/format";
import { ifMatch, networkError, refusal, sendJSON } from "../../lib/request";
import { accountText, amountAndType } from "./text";

export interface Confirmation {
  transaction: Transaction;
  /** It is posted. */
  onPosted: (saved: Transaction) => void;
  /** It changed (409) or was deleted (404) meanwhile: nothing was posted. */
  onGone: (status: number) => void;
  /** The answer came after the dialog was closed (Back). */
  onLate: () => void;
}

const dialog = $<HTMLDialogElement>("#confirm-dialog");
const dayInput = $input("#confirm-date");
const errorEl = $("#confirm-error");
const submitBtn = $button("#confirm-submit");
const cancelBtn = $button("#confirm-cancel");
const CHOOSE_DAY = "Choose today or an earlier day.";

let confirming: Confirmation | null = null; // while the dialog is open
let busy = false;

function setBusy(on: boolean) { busy = submitBtn.disabled = cancelBtn.disabled = on; }

function showError(text: string, focus: HTMLElement) {
  errorEl.textContent = text;
  errorEl.hidden = false;
  focus.focus();
}

export function openConfirm(confirmation: Confirmation): void {
  const { transaction } = confirmation;
  confirming = confirmation;
  const what = [amountAndType(transaction, fmtAmount(transaction.amount)), accountText(transaction), transaction.note && `“${transaction.note}”`];
  $("#confirm-msg").textContent = `${what.filter(Boolean).join(" · ")}, planned for ${fmtDateTime(transaction.spent_at)}.`;
  $("#confirm-note").textContent = "The balances move when you confirm."
    + (transaction.to_amount && transaction.rate_source !== "manual" ? " The market rate is looked up again for this date." : "");
  // The planned day, or today while that is still to come.
  const now = new Date(), planned = new Date(transaction.spent_at);
  dayInput.max = toDay(now);
  dayInput.value = toDay(planned > now ? now : planned);
  errorEl.hidden = true;
  showTime();
  dialog.showModal();
  dayInput.focus();
}

// When it happened, for the chosen day: the planned time on the planned day,
// the current time today, else the planned time of day. isDefault: what the
// server uses by itself when spent_at is left out. null: no day, or a future
// one.
function confirmTime({ spent_at }: Transaction): { at: Date; isDefault: boolean } | null {
  const day = dayInput.value;
  const now = new Date(), planned = new Date(spent_at), today = toDay(now);
  if (day === toDay(planned) && planned <= now) return { at: planned, isDefault: true };
  if (day === today) return { at: now, isDefault: planned > now };
  const spentAt = parseDayTime(day, toTime(planned));
  return spentAt && day < today ? { at: spentAt, isDefault: false } : null;
}

function showTime() {
  const time = confirming && confirmTime(confirming.transaction);
  $("#confirm-when").textContent = time ? `Will be recorded as ${fmtDateTime(time.at)}.` : CHOOSE_DAY;
}

function close() {
  confirming = null;
  if (dialog.open) dialog.close();
}

async function submit() {
  const confirmation = confirming;
  if (!confirmation || busy) return;
  const { transaction, onPosted, onGone, onLate } = confirmation;
  const time = confirmTime(transaction);
  if (!time) {
    showError(CHOOSE_DAY, dayInput);
    return;
  }
  errorEl.hidden = true;
  setBusy(true);
  try {
    const { res, body } = await sendJSON<VersionedReply<Transaction>>("POST", `/api/transactions/${encodeURIComponent(transaction.uid)}/confirm`,
      time.isDefault ? {} : { spent_at: toRFC3339(time.at) }, ifMatch(transaction.version));
    setBusy(false);
    const isGone = res.status === 404 || body.code === "version_conflict";
    if (confirming !== confirmation) onLate();
    else if (res.ok || isGone || res.status === 401) { // 401: the Log in page is shown
      close();
      if (res.ok) onPosted(body);
      else if (isGone) onGone(res.status);
    } else showError(`Not confirmed, it is still planned: ${refusal(body, `the request failed (${res.status})`)}`, submitBtn);
  } catch (err) {
    setBusy(false);
    showError(networkError(err), submitBtn);
  }
}

export const confirmedText = (transaction: Transaction): string =>
  `Confirmed ${amountAndType(transaction, fmtAmount(transaction.amount))}, ${fmtDateTime(transaction.spent_at)}. It is now under Recorded.`;

$form("#confirm-form").addEventListener("submit", (ev) => { ev.preventDefault(); submit(); });
cancelBtn.addEventListener("click", close);
dayInput.addEventListener("input", showTime);
dialog.addEventListener("cancel", (ev) => { if (busy) ev.preventDefault(); });
dialog.addEventListener("close", () => { confirming = null; });
window.addEventListener("popstate", close); // it belongs to the page left
