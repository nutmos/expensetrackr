// Balances: add/edit page (/balances/new, /balances/<uid>/edit).
import type { Balance, BalanceDeleted, BalanceList, BalanceType, Me, VersionedReply } from "../../api";
import { fillCurrencySelect, setCurrency } from "../../lib/currencies";
import { $, $button, $form, $input, $select } from "../../lib/dom";
import { setFlash } from "../../lib/flash";
import { countOf } from "../../lib/format";
import { changeReporter, clearErrors, hideConflict, showFieldErrors, statusLine, submitting } from "../../lib/forms";
import { kindOf } from "../../lib/labels";
import { getJSON, ifMatch, networkError, send, sendJSON } from "../../lib/request";
import { BALANCE_PAGE_RE, returnToList, route } from "../../lib/router";
import type { RouteParams } from "../../lib/router";
import { addCombobox } from "../../widgets/combobox";
import { visits } from "./visits";

/** Body of POST /api/balances and PUT /api/balances/:uid. */
interface BalancePayload {
  name: string;
  type: BalanceType;
  currency: string;
  description: string;
  balance?: string;
  debt?: string;
  limit?: string;
}

const LIST = "/balances";
const form = $form("#balance-form");
const nameInput = $input("#b-name");
const typeSelect = $select("#b-type");
const currencySelect = $select("#b-currency");
const descriptionInput = $input("#b-description");
const balanceInput = $input("#b-balance");
const debtInput = $input("#b-debt");
const limitInput = $input("#b-limit");
const formTitle = $("#b-form-title");
const submitBtn = $button("#b-submit-btn");
const deleteBtn = $button("#b-delete-btn");
const conflictBox = $("#b-conflict");
const setStatus = statusLine($("#b-form-status"));

let editing: Balance | null = null; // balance being edited, or null

const amountText = (balance: Partial<Balance>) =>
  `${kindOf(balance.type) === "asset" ? `balance ${balance.balance}` : `debt ${balance.debt}, limit ${balance.limit}`} ${balance.currency}`;

// Show the amount fields for the selected type; hidden fields are not sent.
function syncTypeFields() {
  const kind = kindOf(typeSelect.value);
  form.querySelectorAll<HTMLElement>(".asset-only").forEach((field) => (field.hidden = kind !== "asset"));
  form.querySelectorAll<HTMLElement>(".liability-only").forEach((field) => (field.hidden = kind !== "liability"));
}

// What differs between adding a balance and editing one.
function setEditMode(isEdit: boolean) {
  typeSelect.disabled = isEdit; // type is immutable once created
  $("#b-type-note").hidden = !isEdit;
  $("#b-edit-hint").hidden = !isEdit;
  $("#b-new-hint").hidden = isEdit;
  deleteBtn.hidden = !isEdit; // Delete lives here, not on the list (issue #226)
}

function resetForm() {
  form.reset();
  typeSelect.value = "payment_account";
  setEditMode(false);
  $("#b-currency-hint").hidden = true;
  hideConflict(conflictBox);
  syncTypeFields();
  clearErrors(form);
  setStatus("");
}

// Default currency for a new balance: the signed-in user's base currency
// from Settings (preferences.base_currency in GET /api/auth/me). Read on
// every visit, so a change in Settings applies at once. "" leaves the
// picker empty: so it is for the first balance of a user who has not
// chosen a base currency, since that balance's currency becomes it (issue
// #277), rather than a default the user did not pick.
async function defaultCurrency(): Promise<{ currency: string; first?: boolean }> {
  try {
    const [me, list] = await Promise.all([getJSON<Me>("/api/auth/me"), getJSON<BalanceList>("/api/balances?include_hidden=1")]);
    if (!me.res.ok || !list.res.ok) return { currency: "" };
    if (!list.body.count && !me.body.base_currency_chosen) return { currency: "", first: true };
    return { currency: me.body.preferences?.base_currency || "" };
  } catch (_) { return { currency: "" }; }
}

async function enterForm({ uid }: RouteParams) {
  const isCurrent = visits.begin();
  editing = null;
  resetForm();
  form.hidden = uid !== undefined; // until loaded
  formTitle.textContent = uid ? "Edit balance" : "Add a balance";
  submitBtn.textContent = uid ? "Save changes" : "Save balance";
  if (uid) return openBalance(uid, isCurrent);
  const [{ currency, first }] = await Promise.all([defaultCurrency(), fillCurrencySelect(currencySelect, { mine: true })]);
  if (!isCurrent()) return;
  $("#b-currency-hint").hidden = !first;
  if (currency && !currencySelect.value) setCurrency(currencySelect, currency);
  nameInput.focus();
}

async function openBalance(uid: string, isCurrent: () => boolean) {
  try {
    const [{ res, body }] = await Promise.all([getJSON<Balance>(`/api/balances/${uid}`), fillCurrencySelect(currencySelect, { mine: true })]);
    if (!isCurrent()) return;
    if (!res.ok) {
      setStatus(res.status === 404 ? "This balance does not exist (it may have been deleted)." : body.error || `Could not load balance (${res.status})`, "bad");
      return;
    }
    editing = body;
    showBalance(body);
  } catch (err) {
    if (isCurrent()) setStatus(networkError(err), "bad");
  }
}

function showBalance(balance: Balance) {
  form.hidden = false;
  formTitle.textContent = `Edit balance “${balance.name}”`;
  nameInput.value = balance.name;
  typeSelect.value = balance.type;
  setCurrency(currencySelect, balance.currency);
  descriptionInput.value = balance.description || "";
  balanceInput.value = balance.balance ?? "";
  debtInput.value = balance.debt ?? "";
  limitInput.value = balance.limit ?? "";
  setEditMode(true);
  syncTypeFields();
  nameInput.focus();
}

// ---- Save ------------------------------------------------------------------

function formPayload(): BalancePayload {
  // The type is fixed after creation; an edit always sends the stored one.
  const type = editing ? editing.type : typeSelect.value as BalanceType;
  return {
    name: nameInput.value.trim(),
    type,
    currency: currencySelect.value.toUpperCase(),
    description: descriptionInput.value.trim(),
    ...(kindOf(type) === "asset"
      ? { balance: balanceInput.value.trim() }
      : { debt: debtInput.value.trim(), limit: limitInput.value.trim() }),
  };
}

const showChanged = changeReporter(conflictBox, setStatus, (uid) => enterForm({ uid }));

async function save() {
  // Edits send the version they were based on (If-Match); a change made
  // meanwhile (a transaction, another tab) is answered with 409.
  const { res, body } = await (editing
    ? sendJSON<VersionedReply<Balance>>("PUT", `/api/balances/${editing.uid}`, formPayload(), ifMatch(editing.version))
    : sendJSON<VersionedReply<Balance>>("POST", "/api/balances", formPayload()));
  if (editing && res.status === 409 && body.code === "version_conflict") {
    const current = body.current || {};
    showChanged(editing.uid,
      `“${current.name || editing.name}” was changed after you opened this page (for example by a transaction or in another tab), so your changes were not saved. ` +
      `It now has ${amountText(current)}. Reload to see the latest values, then make your change again.`,
      "Not saved: changed elsewhere.");
    return;
  }
  if (!res.ok) {
    showFieldErrors(form, body.fields);
    setStatus(editing && res.status === 404 ? "This balance no longer exists (it may have been deleted)."
      : body.error || `Request failed (${res.status})`, "bad");
    return;
  }
  setFlash("balances", `${editing ? "Updated" : "Saved"} “${body.name}”.`, body.uid);
  leaveForm();
}

function leaveForm() {
  editing = null;
  returnToList(LIST, BALANCE_PAGE_RE);
}

const cancelForm = () => returnToList(LIST, BALANCE_PAGE_RE);

// ---- Delete (issue #226) ---------------------------------------------------

const deleteDialog = $<HTMLDialogElement>("#b-delete-dialog");

/** Asks how to remove the balance: resolves "hide", "delete" or "cancel". */
function askDelete({ name, hidden }: Balance): Promise<string> {
  $("#b-delete-title").textContent = `Delete “${name}”?`;
  $("#b-delete-msg").textContent =
    "Deleting the balance also deletes its transactions and undoes their effect on your other balances. This cannot be undone.";
  $button("#b-delete-confirm").textContent = "Delete balance";
  // Hiding is the alternative that keeps the transactions.
  $button("#b-delete-hide").hidden = hidden;
  $("#b-delete-hide-note").hidden = hidden;
  return new Promise((resolve) => {
    deleteDialog.returnValue = "cancel";
    deleteDialog.addEventListener("close", () => resolve(deleteDialog.returnValue || "cancel"), { once: true });
    deleteDialog.showModal();
  });
}

// Delete (or hide) the balance being edited. A change made after the page
// was opened (409) shows the conflict box and nothing is changed.
async function remove() {
  const balance = editing;
  if (!balance) return;
  const choice = await askDelete(balance);
  if (editing !== balance || (choice !== "hide" && choice !== "delete")) return;
  const hide = choice === "hide";
  const url = `/api/balances/${balance.uid}`;
  const { res, body } = await (hide
    ? send<BalanceDeleted>("POST", url + "/hide", ifMatch(balance.version))
    : send<BalanceDeleted>("DELETE", url, ifMatch(balance.version)));
  const done = hide ? "hidden" : "deleted";
  if (res.status === 409) {
    showChanged(balance.uid,
      `“${balance.name}” was changed after you opened this page (for example by a transaction or in another tab), so it was not ${done}. ` +
      "Reload to see the latest values, then try again if you still want to.",
      `Not ${done}: changed elsewhere.`);
    return;
  }
  if (!res.ok && res.status !== 404) {
    setStatus(body.error || `${hide ? "Hide" : "Delete"} failed (${res.status})`, "bad");
    return;
  }
  if (hide) {
    setFlash("balances", `Hid “${balance.name}”. Its transactions are kept; tick “Show hidden” to see it again.`, balance.uid);
    leaveForm();
    return;
  }
  const deletedCount = body.deleted_transactions || 0;
  setFlash("balances", `Deleted “${balance.name}”` + (deletedCount ? ` and ${countOf(deletedCount, "transaction")}.` : "."));
  editing = null;
  // Not back to the balance's own transactions page: it is gone.
  returnToList(LIST);
}

// ---- Init ------------------------------------------------------------------

typeSelect.addEventListener("change", syncTypeFields);
addCombobox(currencySelect); // issue #25: searchable currency
form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  clearErrors(form);
  hideConflict(conflictBox);
  setStatus("");
  submitting(submitBtn, setStatus, save);
});
$button("#b-cancel-btn").addEventListener("click", cancelForm);
deleteBtn.addEventListener("click", () => {
  hideConflict(conflictBox);
  setStatus("");
  submitting(deleteBtn, setStatus, remove);
});
syncTypeFields();

const formRoute = { view: "#view-balance-form", section: "balances", enter: enterForm, onEscape: cancelForm };
route("/balances/new", { ...formRoute, title: "Add balance" });
route("/balances/:uid/edit", { ...formRoute, title: "Edit balance" });
