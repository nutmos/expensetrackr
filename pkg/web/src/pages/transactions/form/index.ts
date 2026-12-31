// Transactions: add/edit page (/transactions/new, /transactions/<uid>/edit).
import type { Transaction, TransactionType, VersionedReply } from "../../../api";
import { currencyScale, fillCurrencySelect, setCurrency } from "../../../lib/currencies";
import { fmtDateTime } from "../../../lib/dates";
import { $, $button, fireChange, link } from "../../../lib/dom";
import { setFlash } from "../../../lib/flash";
import { changeReporter, clearErrors, hideConflict, showFieldErrors, statusLine, submitting } from "../../../lib/forms";
import { isServerRecorded } from "../../../lib/labels";
import { getJSON, ifMatch, networkError, send, sendJSON } from "../../../lib/request";
import { BALANCE_PAGE_RE, returnToList, route } from "../../../lib/router";
import type { RouteParams } from "../../../lib/router";
import { resetCalculators, setCalculatorScale } from "../../../widgets/calculator";
import { addCombobox } from "../../../widgets/combobox";
import { confirmedText, openConfirm } from "../confirm-dialog";
import { balanceByUID, loadBalances, loadCategories } from "../data";
import { refreshIfOpen } from "../list";
import { LIST, PLANNED_LIST } from "../list/filters";
import { accountText, amountAndType } from "../text";
import { canAdd } from "../types";
import { visits } from "../visits";
import { fillCategory, startSplitting, stopSplitting, updateSplitTotal } from "./category";
import { closeCurrencyMenu, currencyFromAccount, openCurrencyMenu, rememberDefaults, restoreDefaults, showCurrency } from "./currency";
import {
  amountInput, closeAccountBox, confirmBtn, currencySelect, currentType, deleteBtn, destinationSelect, directionSelect, entireSaleBox,
  feeInput, foreignAmountInput, foreignCurrencySelect, form, gainLossInput, interestInput, noteInput, page, sourceSelect, submitBtn, typeSelect,
} from "./fields";
import { formPayload } from "./payload";
import { autoPostRadio, choosePlanned, manualPostRadio, plannedBox, resetPlanned, showPlanned, updatePlanned } from "./planned";
import { principalFromAsset, principalFromDebt, resetSale, showTotalPaid, syncSale } from "./principal";
import { refreshMarketRate, resetReceivedAmount, showSavedConversion, transferPair, updateReceivedAmount, useMarketRate } from "./received-amount";
import { dayInput, setSpentAt, showSpentAt, timeInput } from "./spent-at";
import { applyType, showDirectionHint, showTypeMenu } from "./type";
import { fieldFor, pickType, presetBalanceUID, showPicker } from "./type-picker";

const conflictBox = $("#conflict");
const typeHint = $("#type-hint");
const setStatus = statusLine($("#form-status"));
const showChanged = changeReporter(conflictBox, setStatus, (uid) => enter({ uid }));

let loadedForm = ""; // what saving it unchanged would send

// ---- Opening ---------------------------------------------------------------

async function enter({ uid }: RouteParams, query = new URLSearchParams()) {
  const isCurrent = visits.begin();
  page.editing = null;
  const type = query.get("type") ?? "";
  if (!uid && !canAdd(type)) return pickType(presetBalanceUID(query), isCurrent);
  showPicker(false);
  resetForm(canAdd(type) ? type : "expense");
  submitBtn.textContent = uid ? "Save changes" : "Save transaction";
  return uid ? openTransaction(uid, isCurrent) : startNew(presetBalanceUID(query), isCurrent);
}

function resetForm(type: TransactionType) {
  form.reset();
  clearErrors(form);
  hideConflict(conflictBox);
  setStatus("");
  deleteBtn.hidden = confirmBtn.hidden = true; // shown once an existing transaction loads
  submitBtn.disabled = typeSelect.disabled = sourceSelect.disabled = false;
  typeSelect.value = type;
  typeHint.hidden = true;
  showTypeMenu(false);
  closeCurrencyMenu();
  for (const field of [noteInput, amountInput, currencySelect, foreignAmountInput, foreignCurrencySelect, interestInput, feeInput, gainLossInput]) field.value = "";
  resetSale();
  resetPlanned();
  stopSplitting();
  resetCalculators(form);
  resetReceivedAmount();
}

const loadChoices = () => Promise.all([
  loadBalances(),
  loadCategories(),
  fillCurrencySelect(currencySelect, { mine: true }),
  fillCurrencySelect(foreignCurrencySelect, { mine: true }),
]);

async function startNew(presetUID: string, isCurrent: () => boolean) {
  await loadChoices();
  if (!isCurrent()) return;
  // Opened from a balance's page: preselect that balance where it fits this
  // type (it can still be changed). Otherwise the remembered account and
  // currency.
  const preset = balanceByUID(presetUID);
  const presetField = preset && fieldFor(currentType(), preset);
  applyType(presetField === "source" ? presetUID : "", presetField === "destination" ? presetUID : "");
  if (presetField === "source") currencyFromAccount(); else restoreDefaults();
  setNow();
  if (presetField) fireChange(presetField === "source" ? sourceSelect : destinationSelect);
  showCurrency();
  // The amount comes first (issue #284); the account then fills in the
  // currency (issue #137).
  amountInput.focus();
}

async function openTransaction(uid: string, isCurrent: () => boolean) {
  $("#form-title").textContent = "Edit transaction";
  form.hidden = true; // until loaded
  let transaction: Transaction;
  try {
    const [{ res, body }] = await Promise.all([getJSON<Transaction>(`/api/transactions/${uid}`), loadChoices()]);
    if (!isCurrent()) return;
    if (!res.ok) {
      setStatus(res.status === 404 ? "This transaction does not exist (it may have been deleted)." : body.error || `Could not load transaction (${res.status})`, "bad");
      return;
    }
    transaction = body;
  } catch (err) {
    if (isCurrent()) setStatus(networkError(err), "bad");
    return;
  }
  page.editing = transaction;
  showTransaction(transaction);
  form.hidden = false;
  loadedForm = JSON.stringify(formPayload());
  amountInput.focus();
}

function showTransaction(transaction: Transaction) {
  showType(transaction);
  const isPlanned = transaction.status === "planned", isBeginning = transaction.type === "beginning_balance";
  // Deletable from here too (balance adjustments included, issue #194); a
  // beginning balance goes only together with its balance.
  deleteBtn.hidden = isBeginning;
  confirmBtn.hidden = !isPlanned;
  sourceSelect.disabled = isBeginning;

  amountInput.value = transaction.amount;
  setCurrency(currencySelect, transaction.currency);
  directionSelect.value = transaction.adjustment_direction === "decrease" ? "decrease" : "increase";
  interestInput.value = transaction.interest_amount || "";
  feeInput.value = transaction.fee_amount || "";
  gainLossInput.value = transaction.gain_loss || "";
  entireSaleBox.checked = transaction.entire_asset_sale;
  closeAccountBox.checked = transaction.close_account;
  (isPlanned && !transaction.auto_post ? manualPostRadio : autoPostRadio).checked = true;
  noteInput.value = transaction.note || "";
  foreignAmountInput.value = transaction.foreign_amount || "";
  setCurrency(foreignCurrencySelect, transaction.foreign_currency);
  // The saved instant in the device's local time; saving re-stamps it with
  // the device's current offset.
  setSpentAt(new Date(transaction.spent_at));

  applyType(transaction.balance_uid, transaction.to_balance_uid || "");
  showCurrency();
  fillCategory(transaction.category_uid || "");
  if (transaction.splits?.length) startSplitting(transaction.splits);
  dateChanged();
  showSavedConversion(transaction);
}

// A balance adjustment (recorded by a manual balance edit) or beginning
// balance (recorded with its balance) can be edited, but it keeps its type; a
// beginning balance also stays on its balance.
function showType({ type }: Transaction) {
  typeSelect.value = type || "expense";
  typeSelect.disabled = isServerRecorded(type);
  showTypeMenu(false);
  typeHint.hidden = !isServerRecorded(type);
  typeHint.textContent = type === "beginning_balance"
    ? "A beginning balance keeps its type and balance. It must not be dated after the balance's other transactions; an earlier transaction moves it back."
    : "A balance adjustment keeps its type.";
}

function dateChanged() {
  showSpentAt();
  updatePlanned();
}

function setNow() {
  setSpentAt(new Date());
  dateChanged();
}

// ---- Leaving ---------------------------------------------------------------

const cancel = () => returnToList(LIST, BALANCE_PAGE_RE);

function leave() {
  page.editing = null;
  cancel();
}

const GONE = "This transaction no longer exists (it may have been deleted).";
const CHANGED = "This transaction was changed after you opened this page (in another tab or by someone else)";

// ---- Save ------------------------------------------------------------------

async function save() {
  const payload = formPayload(), { editing } = page;
  const { res, body } = await (editing
    ? sendJSON<VersionedReply<Transaction>>("PUT", `/api/transactions/${editing.uid}`, payload, ifMatch(editing.version))
    : sendJSON<VersionedReply<Transaction>>("POST", "/api/transactions", payload));
  if (editing && res.status === 409 && body.code === "version_conflict") {
    const { amount, currency, type } = body.current || {};
    showChanged(editing.uid,
      `${CHANGED}, so your changes were not saved. ` +
      `It is now ${amount} ${currency} (${type}). Reload to see the latest values, then make your change again.`,
      "Not saved: changed elsewhere.");
    return;
  }
  if (!res.ok) {
    showFieldErrors(form, body.fields);
    // Open the hidden menus that have an error to fix.
    if (body.fields?.type) showTypeMenu(true);
    if (body.fields?.currency) openCurrencyMenu();
    setStatus(editing && res.status === 404 ? GONE
      : body.error === "validation failed" ? "Please check the highlighted fields."
      : body.error || `Request failed (${res.status})`, "bad");
    return;
  }
  if (!editing && payload.type === "expense") rememberDefaults(payload.currency, payload.balance_uid);
  if (body.status === "planned") {
    setFlash("transactions",
      `Saved as planned: ${amountAndType(body)}, ${fmtDateTime(body.spent_at)}. It is listed under Planned until ${body.auto_post ? "it is posted" : "you confirm it"}.`,
      body.uid, link("Show planned", PLANNED_LIST));
  } else {
    const done = editing?.status === "planned" ? "Recorded" : editing ? "Updated" : "Saved";
    setFlash("transactions", `${done} ${amountAndType(body)}.`, body.uid);
  }
  leave();
}

// ---- Delete ----------------------------------------------------------------

function confirmDelete(transaction: Transaction) {
  const account = accountText(transaction) || "unknown account";
  const revert = transaction.type === "balance_adjustment"
    ? `\n\nThis balance adjustment ${transaction.adjustment_direction === "decrease" ? "lowered" : "raised"} ${account}; deleting it reverts that change.` : "";
  return confirm(`Delete ${transaction.amount} ${transaction.currency} (${account}) at ${fmtDateTime(transaction.spent_at)}?${revert}`);
}

async function remove(transaction: Transaction) {
  const { res } = await send("DELETE", `/api/transactions/${encodeURIComponent(transaction.uid)}`, ifMatch(transaction.version));
  if (res.status === 409) {
    showChanged(transaction.uid,
      `${CHANGED}, so it was not deleted. Reload to see the latest values, then delete again if you still want to.`,
      "Not deleted: changed elsewhere.");
  } else if (!res.ok && res.status !== 404) {
    setStatus(`Delete failed (${res.status})`, "bad");
  } else {
    setFlash("transactions", `Deleted ${amountAndType(transaction)}.`);
    leave();
  }
}

// ---- Confirm a planned transaction -----------------------------------------

function confirmPlanned(transaction: Transaction) {
  hideConflict(conflictBox);
  // Confirm posts what is saved, so it must not pass over changes made here.
  if (JSON.stringify(formPayload()) !== loadedForm) {
    setStatus("Not confirmed: this page has unsaved changes. Save them first, then confirm.", "bad");
    return;
  }
  setStatus("");
  openConfirm({
    transaction,
    onPosted: (saved) => {
      setFlash("transactions", confirmedText(saved), saved.uid);
      leave();
    },
    onGone: (status) => {
      if (status === 404) setStatus(GONE, "bad");
      else showChanged(transaction.uid,
        `${CHANGED}, so it was not confirmed. Reload to see the latest values, then confirm again if you still want to.`,
        "Not confirmed: changed elsewhere.");
    },
    onLate: refreshIfOpen,
  });
}

// ---- What changes with what ------------------------------------------------
// The updates run in the order given.

function onEach(type: "input" | "change", fields: HTMLElement[], ...updates: (() => void)[]) {
  for (const field of fields) for (const update of updates) field.addEventListener(type, update);
}

onEach("input", [amountInput], showTotalPaid, syncSale, () => updateReceivedAmount());
onEach("change", [sourceSelect], currencyFromAccount, () => useMarketRate(), showDirectionHint);
onEach("change", [destinationSelect], () => useMarketRate(), principalFromAsset, principalFromDebt);
onEach("change", [currencySelect], () => useMarketRate(), showCurrency, showTotalPaid, syncSale, updateSplitTotal);
onEach("input", [dayInput, timeInput], dateChanged);
onEach("change", [dayInput, timeInput], dateChanged);
onEach("change", [dayInput], () => refreshMarketRate()); // it depends on the date only
onEach("change", [plannedBox], choosePlanned, () => {
  // Recording a planned transfer looks its market rate up again: show it.
  if (!plannedBox.checked && page.editing?.status === "planned") refreshMarketRate({ immediate: true });
});
onEach("change", [autoPostRadio, manualPostRadio], showPlanned);

// ---- Init ------------------------------------------------------------------

// Searchable dropdowns (issues #24, #25); the Type select stays a plain one.
addCombobox(sourceSelect);
addCombobox(destinationSelect);
addCombobox(currencySelect);
addCombobox(foreignCurrencySelect, { clearable: true });

// Decimals a calculated amount (issue #206) is rounded to: those of the
// field's currency, else 2.
setCalculatorScale((input) => {
  const currency = input === foreignAmountInput ? foreignCurrencySelect.value
    : (input.id === "to_amount" && transferPair()?.to) || currencySelect.value;
  return currencyScale(currency) ?? 2;
});

form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  clearErrors(form);
  hideConflict(conflictBox);
  setStatus("");
  submitting(submitBtn, setStatus, save);
});
$button("#now-btn").addEventListener("click", setNow);
$button("#cancel-btn").addEventListener("click", cancel);
deleteBtn.addEventListener("click", () => {
  const { editing } = page;
  if (!editing || !confirmDelete(editing)) return;
  setStatus("");
  submitting(deleteBtn, setStatus, () => remove(editing));
});
confirmBtn.addEventListener("click", () => { if (page.editing) confirmPlanned(page.editing); });

const formRoute = { view: "#view-transaction-form", section: "transactions", enter, onEscape: cancel };
route("/transactions/new", { ...formRoute, title: "Add transaction" }); // type picker, or the form with ?type=
route("/transactions/:uid/edit", { ...formRoute, title: "Edit transaction" });
