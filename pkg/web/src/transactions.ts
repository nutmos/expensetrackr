// Transactions: list page (/transactions) and add/edit page
// (/transactions/new, /transactions/<uid>/edit).
// All user data is rendered with textContent / input .value (never innerHTML).
import type {
  AdjustmentDirection, Balance, BalanceList, BalanceType, Category, CategoryList, CategoryType, ConversionRate, ExchangeRate,
  Reply, Transaction, TransactionList, TransactionType, TransactionWriteType, VersionedReply,
} from "./api";
import { Calc } from "./calc";
import { Combobox } from "./combobox";
import { $, $button, $form, $input, $link, $select, $table, errText } from "./dom";
import { App } from "./router";
import type { RouteParams, ShareInfo, StatusKind } from "./router";

/** One part of a split in a request body. */
interface SplitPayload {
  amount: string;
  category_uid: string;
  note?: string;
}

/** Body of POST /api/transactions and PUT /api/transactions/:uid. */
interface TransactionPayload {
  type: TransactionType;
  amount?: string;
  currency: string;
  balance_uid: string;
  spent_at: string;
  status: Transaction["status"];
  auto_post: boolean;
  note: string;
  to_balance_uid?: string;
  to_amount?: string;
  category_uid?: string;
  splits?: SplitPayload[];
  adjustment_direction?: AdjustmentDirection;
  interest_amount?: string;
  fee_amount?: string;
  close_account?: boolean;
  gain_loss?: string;
  entire_asset_sale?: boolean;
  foreign_amount?: string;
  foreign_currency?: string;
}

/** The currencies of a cross-currency transfer. */
interface CurrencyPair {
  from: string;
  to: string;
}

/** A market rate loaded for the form; day: the date it was asked for. */
interface Quote extends CurrencyPair {
  rate: string;
  date: string;
  day: string;
  source?: ExchangeRate["source"];
}

/** The rows of one day in the list: its <tbody> and heading cells. */
interface DayGroup {
  body: HTMLTableSectionElement;
  items: Transaction[];
  spentTd: HTMLTableCellElement;
  curTd: HTMLTableCellElement;
}

const { cell } = App;
const form = $form("#transaction-form");
// Date and time are separate fields (issue #163): a date picker and an
// hour:minute time; seconds and milliseconds are always saved as 0.
const spentDateInput = $input("#spent_date");
const spentTimeInput = $input("#spent_time");
const statusEl = $("#form-status");
// The list has one <tbody> per day, headed by the date and that day's
// spent total (issue #282); rows show only the time.
const txTable = $table("#transaction-table");
let dayGroups = new Map<string, DayGroup>(); // by "YYYY-MM-DD"
const listStatus = $("#list-status");
const allDatesBtn = $button("#show-all-dates");
const totalsEl = $("#totals");
const fmtAmount = App.fmtAmount;
const loadMoreBtn = $button("#tx-load-more");
// The list loads PAGE_SIZE rows at a time; "Load more" fetches the next
// page with the API's next_cursor (issue #86).
const PAGE_SIZE = 100;
let loaded: Transaction[] = []; // rows shown in the list, in order
let nextCursor: string | null = null; // cursor for the next page, or null on the last one
const LIST = "/transactions";
const PLANNED_LIST = LIST + "?status=planned";
let plannedView = false; // the list shows planned transactions (?status=planned)
const LS_KEY = "expense-log:last";
// Form state: null on the add page, else the transaction being edited.
let editing: Transaction | null = null;
let loadedForm = ""; // what saving it unchanged would send
// All balances (for the source/destination dropdowns), from GET /api/balances.
let allBalances: Balance[] = [];
// All categories (dropdown + list names), from GET /api/categories.
let allCategories: Category[] = [];
// Cross-currency transfer state: fxManual is true once the user typed the
// received amount (then it is sent as to_amount); otherwise the server
// converts with the Frankfurter rate and the field shows a preview.
let fxManual = false;
let fxGen = 0;
let fxTimer: number | undefined;
// Last market rate loaded for the form ; lets
// an amount change re-convert at once instead of waiting for a lookup.
let fxQuote: Quote | null = null;
// Bumped on every page entry so a slow response for a page we already
// left is ignored.
let gen = 0;

const pad = (n: number, w = 2) => String(Math.abs(n)).padStart(w, "0");

// "YYYY-MM-DD" and "HH:MM" in the browser's local time (values for the
// date and time inputs).
function toDateValue(d: Date) {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}
function toTimeValue(d: Date) {
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// "+08:00" style offset for the given instant in the browser's time zone
// (computed per date, so daylight-saving changes are handled).
function offsetString(d: Date) {
  const mins = -d.getTimezoneOffset();
  const sign = mins >= 0 ? "+" : "-";
  return `${sign}${pad(Math.floor(Math.abs(mins) / 60))}:${pad(Math.abs(mins) % 60)}`;
}

// RFC 3339 timestamp in the browser's zone with seconds zeroed,
// e.g. 2026-10-06T21:06:00+08:00.
function toRFC3339(d: Date) {
  return `${toDateValue(d)}T${toTimeValue(d)}:00${offsetString(d)}`;
}

// The entered date ("YYYY-MM-DD") and time ("HH:MM", any seconds ignored)
// as a browser-local Date, or null if either is missing or invalid.
function parseLocalInput(date: string, time: string) {
  const dm = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date || "");
  const tm = /^(\d{2}):(\d{2})/.exec(time || "");
  if (!dm || !tm) return null;
  const d = new Date(+dm[1], +dm[2] - 1, +dm[3], +tm[1], +tm[2], 0, 0);
  return isNaN(d.getTime()) ? null : d;
}

// Put an instant into the date and time fields (device-local, minute precision).
function setSpentAt(d: Date) {
  const ok = !isNaN(d.getTime());
  spentDateInput.value = ok ? toDateValue(d) : "";
  spentTimeInput.value = ok ? toTimeValue(d) : "";
  showPickerText();
}

// Show the date as "DD MMM YYYY" and the time as "HH:mm" (or "h:mm AM/PM"
// on a 12-hour device, issue #234) over the native inputs, whose own text
// follows the browser locale (issue #163).
function showPickerText() {
  const date = spentDateInput.value, time = spentTimeInput.value;
  const d = parseLocalInput(date, "00:00");
  const dateText = d ? App.fmtDate(d) : "";
  const timeText = /^\d{2}:\d{2}/.test(time) ? App.fmtTime(time.slice(0, 5)) : "";
  for (const [inp, text] of [[spentDateInput, dateText], [spentTimeInput, timeText]] as const) {
    const field = inp.parentElement as HTMLElement;
    $(".picker-text", field).textContent = text;
    field.classList.toggle("has-value", !!text);
  }
}

// The RFC 3339 value the form would submit: the entered wall-clock time in
// the device's time zone, with the device's offset for that date (DST-aware).
function composedSpentAt() {
  const d = parseLocalInput(spentDateInput.value, spentTimeInput.value);
  return d ? toRFC3339(d) : null;
}

function setNow() {
  setSpentAt(new Date());
  updatePreview();
}

function updatePreview() {
  showPickerText();
  const v = composedSpentAt();
  let text = v ? "Will be saved as " + shownTime(v) : "Enter a date and time";
  if (v && editing && shownTime(v) !== shownTime(editing.spent_at)) text += ` (was ${shownTime(editing.spent_at)})`;
  $("#spent-at-preview").textContent = text;
  updatePlanned();
}

// ---- Planned (docs/planned-transactions.md) -------------------------------
// The Planned switch is offered when the date and time are later than now,
// and always for a transaction that is planned already.
const plannedBox = $input("#planned");
let plannedByHand: boolean | null = null; // set by the user, or null
let plannedLost = false; // it was on until the date moved out of the future
// How the entered time compares with now; kept while it is half typed.
let spentLater = false, spentAfterToday = false;

function resetPlanned() {
  plannedByHand = null;
  plannedLost = spentLater = spentAfterToday = false;
  plannedBox.checked = false;
  $input("#auto_post").checked = true;
}

// Show, hide and set the switch after a change of date or type. A new
// transaction dated after today is planned until the user says otherwise;
// an edited one keeps its status until then.
function updatePlanned() {
  const day = spentDateInput.value;
  const d = parseLocalInput(day, spentTimeInput.value);
  if (d && !day.startsWith("0")) { // "0202-…": the year is being typed
    spentLater = d.getTime() > Date.now();
    spentAfterToday = day > toDateValue(new Date());
  }
  const wasPlanned = editing?.status === "planned";
  const available = !SERVER_TYPES.has(currentType()) && (wasPlanned || spentLater);
  plannedLost = !available && (plannedLost || plannedBox.checked);
  plannedBox.checked = available && (plannedByHand ?? (editing ? wasPlanned : spentAfterToday));
  $("#planned-field").hidden = !available;
  showPlanned();
}

// What goes with the switch: the choice for the date, and the notes.
function showPlanned() {
  const on = plannedBox.checked;
  $("#planned-choice").hidden = !on;
  $("#fx-planned").hidden = !on;
  // When the balances move, then how (EFFECT).
  let when = "";
  if (on) {
    const at = composedSpentAt();
    when = !$input("#auto_post").checked ? "Planned: the balances move once you confirm it, not when you save."
      : !spentLater ? "Planned: its date has passed, so the balances move shortly after you save."
      : `Planned: the balances move on ${at ? shownTime(at) : "that date"}, not when you save.`;
    if (editing?.status === "posted") when += " Saving reverses what it already did to them.";
  } else if (editing?.status === "planned") when = "No longer planned: the balances move when you save.";
  else if (plannedLost) when = `Not planned, because the date is no longer in the future: ${editing ? "it stays recorded." : "the balances move when you save."}`;
  else if (!editing && spentLater) when = "Not planned: the balances move when you save, although the date is still to come.";
  const text = [when, EFFECT[currentType()]].filter(Boolean).join(" ");
  const note = $("#auto-adjust-note"); // a live region: don't repeat the same text
  if (note.textContent !== text) note.textContent = text;
}

// "DD MMM YYYY HH:mm" (12-hour on a 12-hour device) in the device's time
// zone (raw value if unparsable).
const shownTime = (rfc3339: string) => App.fmtDateTime(rfc3339);

const setStatus = (text: string, kind?: StatusKind) => App.setStatus(statusEl, text, kind);
const conflictBox = $("#conflict");

function rememberDefaults(currency: string, balanceUID: string) {
  try { localStorage.setItem(LS_KEY, JSON.stringify({ currency, balance_uid: balanceUID })); } catch (_) {}
}

function restoreDefaults() {
  try {
    const v = JSON.parse(localStorage.getItem(LS_KEY) || "{}");
    if (v.currency) App.setCurrency($select("#currency"), v.currency);
    if (v.balance_uid) $select("#balance_uid").value = v.balance_uid;
  } catch (_) {}
  // Default the currency to the selected account's currency.
  currencyFromBalance();
}

/** A value for some transaction types. */
type ByType<T> = Partial<Record<TransactionType, T>>;

// Which balance types may be the source (balance_uid) for each type.
const SOURCE_TYPES: Record<TransactionType, BalanceType[]> = {
  expense: ["payment_account", "credit_card"],
  income: ["payment_account", "credit_card"],
  transfer: ["payment_account", "credit_card", "other_asset", "other_liability"],
  asset_purchase: ["payment_account", "credit_card"],
  return_on_investment: ["payment_account", "credit_card"],
  asset_sale: ["payment_account", "credit_card"],
  repay_debt: ["payment_account"],
  // Only when editing one (they are recorded by manual balance edits).
  balance_adjustment: ["payment_account", "credit_card", "other_asset", "other_liability"],
  // Only when editing one (recorded with each balance; its balance is fixed).
  beginning_balance: ["payment_account", "credit_card", "other_asset", "other_liability"],
};
// Which balance types may be the destination (to_balance_uid).
const DEST_TYPES: ByType<BalanceType[]> = {
  transfer: SOURCE_TYPES.transfer,
  asset_purchase: ["other_asset"],
  // Link only: the investment the return came from; its value does not change.
  return_on_investment: ["other_asset"],
  asset_sale: ["other_asset"],
  repay_debt: ["credit_card", "other_liability"],
};
const DEST_HINT: ByType<string> = {
  transfer: "Any balance (e.g. pay a credit card, save to an asset, repay a loan).",
  asset_purchase: "Other assets only (the asset you bought).",
  return_on_investment: "Other assets only (the investment this return is tied to).",
  asset_sale: "Other assets only (its value goes down by the principal).",
  repay_debt: "Credit cards and other liabilities (its debt goes down).",
};
const DEST_LABEL: ByType<string> = { return_on_investment: "Investment", asset_sale: "Asset sold", repay_debt: "Debt repaid" };
// Category type used by each transaction type (asset purchases use expense
// categories; returns on investment use income categories; an asset sale
// uses an income category for a gain and an expense category for a loss).
const CATEGORY_TYPE: ByType<CategoryType> = { expense: "expense", income: "income", asset_purchase: "expense", return_on_investment: "income", repay_debt: "expense" };
function categoryType(t: TransactionType) {
  if (t === "asset_sale") return isLoss() ? "expense" : "income";
  return CATEGORY_TYPE[t];
}
// Types that do not require a category. A transfer never has one; a debt
// repayment may have an (expense) category for its interest and fees only,
// and an asset sale one for its gain or loss only, so their category field
// is shown only while those are filled in.
const NO_CATEGORY = new Set<TransactionType>(["transfer", "repay_debt", "asset_sale", "balance_adjustment", "beginning_balance"]);
// Whether the category field applies to type t in the current form.
function categoryShown(t: TransactionType) {
  return !NO_CATEGORY.has(t) || (t === "repay_debt" && hasCharges()) || (t === "asset_sale" && hasGainLoss());
}
// Gain / loss typed into the form (asset sales only); a leading "-" is a loss.
function hasGainLoss() { return /[1-9]/.test($input("#gain_loss").value); }
function isLoss() { return $input("#gain_loss").value.trim().startsWith("-"); }
// Total received and gain / loss of an asset sale fill each other in
// (issue #204): received = principal + gain_loss. saleFrom is the input
// the user typed in last; changing the principal (or the currency) keeps
// that one and recomputes the other. Exact via BigInt minor units.
let saleFrom: "gain" | "received" = "gain";
function saleMinor(v: string, scale: number) {
  const neg = v.startsWith("-");
  const [i, f = ""] = v.replace("-", "").split(".");
  const n = BigInt(i + f.padEnd(scale, "0"));
  return neg ? -n : n;
}
function saleFormat(n: bigint, scale: number) { return (n < 0n ? "-" : "") + formatMinor(n < 0n ? -n : n, scale); }
function syncSale() {
  const recv = $input("#sale_received"), gain = $input("#gain_loss"), err = $("#sale-received-err");
  err.textContent = "";
  if (currentType() !== "asset_sale") return;
  const p = $input("#amount").value.trim();
  const g = gain.value.trim();
  const r = recv.value.trim().replace(/[,\s]/g, "");
  const principalOK = /^\d+(\.\d+)?$/.test(p);
  const scaleOf = (...vs: string[]) => Math.max(currencyScale.get($select("#currency").value.toUpperCase()) ?? 0, ...vs.map((v) => (v.split(".")[1] || "").length));
  if (saleFrom === "received") {
    if (!r) { if (gain.value) { gain.value = ""; fillCategories(currentType()); } return; }
    if (!/^\d+(\.\d+)?$/.test(r)) { err.textContent = "Enter a positive amount, e.g. 1050.00."; return; }
    if (!principalOK) return;
    const scale = scaleOf(p, r);
    const diff = saleMinor(r, scale) - saleMinor(p, scale);
    const next = diff === 0n ? "" : saleFormat(diff, scale);
    if (gain.value !== next) { gain.value = next; fillCategories(currentType()); }
    return;
  }
  recv.value = "";
  if (!principalOK || (g && !/^-?\d+(\.\d+)?$/.test(g))) return;
  const scale = scaleOf(p, g);
  const total = saleMinor(p, scale) + (g ? saleMinor(g, scale) : 0n);
  if (total < 0n) return; // the server explains: a loss can't exceed the principal
  recv.value = formatMinor(total, scale);
}
// Entire asset sale: switching it on (or picking another asset while it is
// on) fills in the principal with the asset's current balance (what is
// left to sell); the user can still change it afterwards. A balance of 0
// (the principal was already recovered) fills in 0: everything received
// is then a gain (issue #257).
function principalFromAsset() {
  if (currentType() !== "asset_sale" || !$input("#entire_asset_sale").checked) return;
  const b = balanceByUID($select("#to_balance_uid").value);
  const v = b ? String(b.balance ?? "").trim() : "";
  if (/^\d+(\.\d+)?$/.test(v)) {
    $input("#amount").value = v;
    syncSale();
  }
}
// Closing repayment: switching it on (or picking another card or loan
// while it is on) fills in the principal with the remaining debt; the user
// can still change it afterwards.
function principalFromDebt() {
  if (currentType() !== "repay_debt" || !$input("#close_account").checked) return;
  const b = balanceByUID($select("#to_balance_uid").value);
  const v = b ? String(b.debt ?? "").trim() : "";
  if (/^\d+(\.\d+)?$/.test(v) && /[1-9]/.test(v)) {
    $input("#amount").value = v;
    updateChargesTotal();
  }
}
// Interest / fees typed into the form (debt repayments only).
function hasCharges() { return /[1-9]/.test($input("#interest_amount").value) || /[1-9]/.test($input("#fee_amount").value); }
// "Total paid" line under the interest/fee inputs, exact via BigInt.
function updateChargesTotal() {
  const out = $("#charges-total");
  out.textContent = "";
  if (currentType() !== "repay_debt" || !hasCharges()) return;
  const parts = [$input("#amount").value, $input("#interest_amount").value, $input("#fee_amount").value].map((v) => v.trim()).filter(Boolean);
  if (!parts.every((v) => /^\d+(\.\d+)?$/.test(v))) return;
  const cur = $select("#currency").value.toUpperCase();
  const scale = Math.max(currencyScale.get(cur) ?? 0, ...parts.map((v) => (v.split(".")[1] || "").length));
  const total = parts.reduce((s, v) => {
    const [i, f = ""] = v.split(".");
    return s + BigInt(i + f.padEnd(scale, "0"));
  }, 0n);
  out.textContent = `Total paid: ${fmtAmount(formatMinor(total, scale))}${cur ? " " + cur : ""}.`;
}
// ---- Splits (issue #237) ---------------------------------------------------
// An expense or income can be split into parts, each with its own amount,
// category and note. While split, the single category field is hidden and
// the amount is the total of the parts (read-only; the server computes it,
// so it is not sent).
const SPLIT_TYPES = new Set<TransactionType>(["expense", "income"]);
const MAX_SPLITS = 50;
let splitting = false;
const splitRows = () => [...$("#splits-list").querySelectorAll<HTMLElement>(".split-row")];
// Options of a split's category select: the categories of the type's kind.
function fillSplitCategory(sel: HTMLSelectElement, t: TransactionType, keep?: string) {
  const want = keep ?? sel.value;
  const ct = categoryType(t);
  sel.replaceChildren(Object.assign(document.createElement("option"), { value: "", textContent: "Category…" }));
  for (const c of allCategories) {
    if (c.type === ct) sel.append(Object.assign(document.createElement("option"), { value: c.uid, textContent: c.name }));
  }
  sel.value = want && [...sel.options].some((o) => o.value === want) ? want : "";
}
// Field names follow the API's error keys (splits[i].amount, ...), so
// App.showFieldErrors puts each message under its row.
function renumberSplits() {
  splitRows().forEach((row, i) => {
    for (const f of ["amount", "category_uid", "note"]) {
      const name = `splits[${i}].${f}`;
      const input = $input(`[data-split="${f}"]`, row); // category_uid: a select
      input.name = name;
      input.setAttribute("aria-label", `Split ${i + 1} ${f === "category_uid" ? "category" : f}`);
      $(`.err[data-split="${f}"]`, row).dataset.for = name;
    }
    const rm = $button(".split-remove", row);
    rm.setAttribute("aria-label", `Remove split ${i + 1}`);
  });
  const n = splitRows().length;
  for (const rm of $("#splits-list").querySelectorAll<HTMLButtonElement>(".split-remove")) rm.disabled = n <= 2;
  $button("#split-add").disabled = n >= MAX_SPLITS;
}
function addSplitRow(sp: Partial<SplitPayload> = {}) {
  const row = document.createElement("div");
  row.className = "split-row";
  const amount = Object.assign(document.createElement("input"), { type: "text", inputMode: "decimal", autocomplete: "off", placeholder: "Amount", className: "split-amount", value: sp.amount || "" });
  amount.dataset.calc = "";
  amount.dataset.split = "amount";
  const cat = Object.assign(document.createElement("select"), { className: "split-category" });
  cat.dataset.split = "category_uid";
  const note = Object.assign(document.createElement("input"), { type: "text", maxLength: 200, placeholder: "Note (optional)", className: "split-note", value: sp.note || "" });
  note.dataset.split = "note";
  const rm = Object.assign(document.createElement("button"), { type: "button", className: "secondary split-remove", textContent: "×" });
  rm.addEventListener("click", () => { row.remove(); renumberSplits(); updateSplitTotal(); });
  const errs = document.createElement("div");
  errs.className = "split-errs";
  for (const f of ["amount", "category_uid", "note"]) {
    const e = Object.assign(document.createElement("small"), { className: "err" });
    e.dataset.split = f;
    errs.append(e);
  }
  row.append(amount, cat, note, rm, errs);
  $("#splits-list").append(row);
  fillSplitCategory(cat, currentType(), sp.category_uid || "");
  Combobox.enhance(cat);
  Calc.setup(amount);
  amount.addEventListener("input", updateSplitTotal);
  renumberSplits();
  return row;
}
// The amount field shows the total of the split amounts (exact, BigInt).
function updateSplitTotal() {
  if (!splitting) return;
  const parts = splitRows().map((r) => $input(".split-amount", r).value.trim().replace(/[,\s]/g, "")).filter(Boolean);
  if (!parts.every((v) => /^\d+(\.\d+)?$/.test(v))) return; // an expression or a typo: keep the last total
  const scale = Math.max(currencyScale.get($select("#currency").value.toUpperCase()) ?? 0, ...parts.map((v) => (v.split(".")[1] || "").length));
  const total = parts.reduce((sum, v) => {
    const [i, f = ""] = v.split(".");
    return sum + BigInt(i + f.padEnd(scale, "0"));
  }, 0n);
  const next = parts.length ? formatMinor(total, scale) : "";
  if ($input("#amount").value !== next) {
    $input("#amount").value = next;
    $input("#amount").dispatchEvent(new Event("input", { bubbles: true }));
  }
}
// Turn split mode on (with the given splits, or the current amount and
// category plus an empty row) or off (the first split's category becomes
// the category; the total stays as the amount).
function setSplitting(on: boolean, splits?: SplitPayload[]) {
  const amount = $input("#amount");
  if (on && !splitting) {
    $("#splits-list").replaceChildren();
    const init: Partial<SplitPayload>[] = splits && splits.length ? splits : [{ amount: amount.value.trim(), category_uid: $select("#category_uid").value }, {}];
    splitting = true;
    init.forEach((sp) => addSplitRow(sp));
  } else if (!on && splitting) {
    const first = splitRows()[0];
    const cat = first ? $select(".split-category", first).value : "";
    splitting = false;
    $("#splits-list").replaceChildren();
    if (cat) $select("#category_uid").value = cat;
  }
  $("#splits-field").hidden = !splitting;
  amount.readOnly = splitting;
  if (amount._calcToggle) amount._calcToggle.hidden = splitting;
  if (splitting && amount._calcPad) amount._calcPad.hidden = true;
  if (SPLIT_TYPES.has(currentType())) $("#amount-label").textContent = splitting ? "Amount (total of the splits)" : "Amount";
  fillCategories(currentType());
  updateSplitTotal();
}
// Payload splits as the API takes them.
function splitPayload() {
  return splitRows().map((r) => {
    const sp: SplitPayload = { amount: $input(".split-amount", r).value.trim(), category_uid: $select(".split-category", r).value };
    const note = $input(".split-note", r).value.trim();
    if (note) sp.note = note;
    return sp;
  });
}

// Types that may record a foreign-currency amount (reference only; never
// moves a balance). Transfers use to_amount instead.
const FOREIGN_TYPES = new Set<TransactionType>(["expense", "income", "asset_purchase", "return_on_investment"]);
const SOURCE_LABEL: Record<TransactionType, string> = { expense: "Payment account", income: "Received into", transfer: "From (source)", asset_purchase: "Paid from", return_on_investment: "Received into", asset_sale: "Received into", repay_debt: "Paid from", balance_adjustment: "Adjusted balance", beginning_balance: "Balance" };
const SOURCE_HINT: Record<TransactionType, string> = {
  expense: "Payment accounts and credit cards.",
  income: "Payment accounts and credit cards (e.g. cash rebates).",
  transfer: "Any balance.",
  asset_purchase: "Payment accounts and credit cards.",
  return_on_investment: "Payment accounts and credit cards.",
  asset_sale: "Payment accounts and credit cards (where the sale proceeds arrive).",
  repay_debt: "Payment accounts.",
  balance_adjustment: "Any balance.",
  beginning_balance: "The balance it starts; it cannot change.",
};
// What saving does to the balances, one sentence for the selected type
// (issue #279), shown above Save.
const EFFECT: Record<TransactionType, string> = {
  expense: "Lowers the account’s balance, or raises the card’s debt.",
  income: "Raises the account’s balance, or lowers the card’s debt.",
  transfer: "Moves the amount from the source to the destination.",
  asset_purchase: "Pays like an expense and raises the asset’s value by the same amount.",
  return_on_investment: "Raises the account’s balance; the asset’s value is unchanged.",
  asset_sale: "Lowers the asset’s value by the principal; the account receives the principal plus the gain (or minus the loss).",
  repay_debt: "Lowers the account’s balance by the principal plus any interest and fees, and the debt by the principal.",
  balance_adjustment: "Editing it moves its balance by the difference.",
  beginning_balance: "Editing it moves its balance by the difference.",
};
// Display names of transaction types (the API uses the lowercase values).
const TYPE_LABEL: Record<TransactionType, string> = { expense: "Expense", income: "Income", transfer: "Transfer", asset_purchase: "Asset Purchase", return_on_investment: "Return on Investment", asset_sale: "Asset Sale", repay_debt: "Repay Debt", balance_adjustment: "Balance Adjustment", beginning_balance: "Beginning Balance" };
// Types recorded by the server (by balance edits and with each balance):
// editable, but they keep their type; they have a direction (+/−).
const SERVER_TYPES = new Set<TransactionType>(["balance_adjustment", "beginning_balance"]);
// Account column text: "from → to"; a return on investment and an asset
// sale flow from the asset into the receiving account.
function accountText(e: Transaction) {
  if (e.type === "return_on_investment" || e.type === "asset_sale") return `${e.to_account || "?"} → ${e.account || "?"}`;
  if (DEST_TYPES[e.type]) return `${e.account || "?"} → ${e.to_account || "?"}`;
  return e.account || "";
}
const LIABILITY = new Set<BalanceType>(["credit_card", "other_liability"]);
// Minor-unit digits per currency code, from GET /api/currencies (scale).
let currencyScale = new Map<string, number>();
// Decimals a calculated amount (issue #206) is rounded to: the currency of
// the field (received amount: the destination's; foreign amount: the
// chosen foreign currency; otherwise the transaction's), else 2.
Calc.setScale((input) => {
  let cur = $select("#currency").value;
  if (input.id === "to_amount") { const p = fxPair(); if (p) cur = p.to; }
  else if (input.id === "foreign_amount") cur = $select("#foreign_currency").value;
  return currencyScale.get(String(cur || "").toUpperCase()) ?? 2;
});

// Amount shown in a balance option (issues #28, #188): assets show their
// balance, liabilities their debt as a positive amount; negatives (an
// overdrawn account, a card in credit) in brackets.
function balanceAmountText(b: Balance) {
  const v = String((LIABILITY.has(b.type) ? b.debt : b.balance) ?? "0").trim() || "0";
  const scale = currencyScale.get(b.currency);
  const opts: Intl.NumberFormatOptions = { style: "currency", currency: b.currency };
  if (scale !== undefined) { opts.minimumFractionDigits = scale; opts.maximumFractionDigits = scale; }
  const neg = v.startsWith("-") && !/^-0*\.?0*$/.test(v);
  const abs = v.replace(/^[-+]/, "");
  let text: string;
  try { text = new Intl.NumberFormat(undefined, opts).format(abs as `${number}`); } catch (_) { text = abs; }
  return neg ? `(${text})` : text;
}
// Plural headings for <optgroup>s in the balance dropdowns, matching
// the Balances list page. Empty types are omitted.
const BALANCE_TYPE_GROUP: Record<BalanceType, string> = {
  payment_account: "Payment accounts",
  credit_card: "Credit cards",
  other_asset: "Other assets",
  other_liability: "Other liabilities",
};
// "Wallet · $50.00": name and current amount (no uid, code or type).
// The type is the optgroup heading; typing a group name (e.g. "card")
// still lists that group because the combobox matches against it.
function balanceLabel(b: Balance) {
  return `${b.name} · ${balanceAmountText(b)}`;
}

function fillSelect(sel: HTMLSelectElement, types: BalanceType[], keep: string) {
  sel.replaceChildren(Object.assign(document.createElement("option"), { value: "", textContent: "Select a balance…" }));
  for (const type of types) {
    // Hidden balances are offered only when already selected (editing an
    // older transaction on one).
    const rows = allBalances.filter((b) => b.type === type && (!b.hidden || b.uid === keep));
    if (!rows.length) continue;
    const group = document.createElement("optgroup");
    group.label = BALANCE_TYPE_GROUP[type] || type;
    for (const b of rows) {
      const opt = document.createElement("option");
      opt.value = b.uid;
      opt.textContent = balanceLabel(b) + (b.hidden ? " (hidden)" : "");
      group.append(opt);
    }
    sel.append(group);
  }
  if (keep && [...sel.options].some((o) => o.value === keep)) sel.value = keep;
}

function currentType() { return ($select("#type").value || "expense") as TransactionType; }

// ---- Cross-currency transfers (docs/exchange-rates.md) --------------------

const balanceByUID = (uid: string) => allBalances.find((x) => x.uid === uid);
// Decimal string -> BigInt minor units at scale (null if not a plain decimal).
function toMinor(str: string, scale: number) {
  const m = /^(\d+)(?:\.(\d+))?$/.exec(String(str).trim());
  if (!m) return null;
  const frac = (m[2] || "");
  if (frac.length > scale) return null;
  return BigInt(m[1] + frac.padEnd(scale, "0"));
}
function minorToString(v: bigint, scale: number) {
  let s = v.toString().padStart(scale + 1, "0");
  return scale ? s.slice(0, -scale) + "." + s.slice(-scale) : s;
}
// amount (source scale) * rate, rounded half up to the destination scale.
function convert(amount: string, fromScale: number, rate: string, toScale: number) {
  const a = toMinor(amount, fromScale);
  const rm = /^(\d+)(?:\.(\d+))?$/.exec(rate);
  if (a === null || !rm) return null;
  const k = (rm[2] || "").length;
  const r = BigInt(rm[1] + (rm[2] || ""));
  const shift = fromScale + k - toScale; // product has fromScale+k decimals
  let num = a * r;
  if (shift <= 0) return minorToString(num * 10n ** BigInt(-shift), toScale);
  const div = 10n ** BigInt(shift);
  return minorToString((num * 2n + div) / (div * 2n), toScale);
}
// ---- Conversion rates (both directions; display only, never sent) --------
// The API returns conversion_rates ([{from,to,rate}], rate = to_amount /
// amount and its inverse, 10 significant digits). For the live form preview
// the same values are computed here exactly with BigInt.
const RATE_SIG = 10;   // like the server's exchange_rate / conversion_rates
const SHOW_SIG = 6;    // display rounding; the full value is in the tooltip
// num/den (positive BigInts) as a decimal string with sig significant
// digits, rounded half up, trailing zeros trimmed. "" if not positive.
function roundSig(num: bigint, den: bigint, sig: number) {
  if (num <= 0n || den <= 0n) return "";
  const lo = 10n ** BigInt(sig - 1), hi = 10n ** BigInt(sig);
  let n = num, d = den, k = 0; // value = (n/d) / 10^k
  while (n / d >= hi) { d *= 10n; k--; }
  while (n / d < lo) { n *= 10n; k++; }
  let q = (n * 2n + d) / (d * 2n);
  if (q >= hi) { q /= 10n; k--; }
  let str = q.toString();
  if (k <= 0) return str + "0".repeat(-k);
  if (str.length <= k) str = "0".repeat(k - str.length + 1) + str;
  return (str.slice(0, -k) + "." + str.slice(-k)).replace(/\.?0+$/, "");
}
// "0.0397" -> [397n, 10000n]; null if not a plain positive decimal.
function decimalFrac(str: string): [bigint, bigint] | null {
  const m = /^(\d+)(?:\.(\d+))?$/.exec(String(str ?? "").trim());
  if (!m) return null;
  const num = BigInt(m[1] + (m[2] || "")), den = 10n ** BigInt((m[2] || "").length);
  return num > 0n ? [num, den] : null;
}
// Display form of a rate string: SHOW_SIG significant digits (but never
// fewer than its whole-number digits, e.g. 1 BTC = 4123456 USD).
function showRate(rate: string) {
  const f = decimalFrac(rate);
  if (!f) return "";
  return roundSig(f[0], f[1], Math.max(SHOW_SIG, (f[0] / f[1]).toString().length));
}
// Both directions from the form values, with the server's formula:
// to_amount / amount and amount / to_amount (exact, from minor units).
function formConversionRates(p: CurrencyPair, amount: string, toAmount: string): ConversionRate[] | null {
  const fs = currencyScale.get(p.from) ?? 2, ts = currencyScale.get(p.to) ?? 2;
  const a = toMinor(amount, fs), t = toMinor(toAmount, ts);
  if (a === null || t === null || a <= 0n || t <= 0n) return null;
  const fwdNum = t * 10n ** BigInt(fs), fwdDen = a * 10n ** BigInt(ts);
  return [
    { from: p.from, to: p.to, rate: roundSig(fwdNum, fwdDen, RATE_SIG) },
    { from: p.to, to: p.from, rate: roundSig(fwdDen, fwdNum, RATE_SIG) },
  ];
}
// [{from,to,rate}] -> ["1 THB = 0.0397 SGD", "1 SGD = 25.1889 THB"] ([] when absent).
function conversionLines(rates: ConversionRate[] | null) {
  if (!Array.isArray(rates)) return [];
  return rates.filter((r) => r && r.from && r.to && showRate(r.rate))
    .map((r) => ({ text: `1 ${r.from} = ${showRate(r.rate)} ${r.to}`, full: `1 ${r.from} = ${r.rate} ${r.to}` }));
}
// Render both directions under the Received amount field (hidden if none).
function renderConversion(rates: ConversionRate[] | null) {
  const box = $("#fx-conv");
  const lines = $("#fx-field").hidden ? [] : conversionLines(rates);
  box.replaceChildren(...lines.map((l) => {
    const span = document.createElement("span");
    span.className = "fx-conv-line";
    span.textContent = l.text;
    span.title = l.full;
    return span;
  }));
  box.hidden = lines.length === 0;
}
// Live preview from the current Amount and Received amount.
function updateConversion() {
  const p = fxPair();
  renderConversion(p ? formConversionRates(p, $input("#amount").value, $input("#to_amount").value) : null);
}

function fxPair(): CurrencyPair | null {
  if (currentType() !== "transfer") return null;
  const src = balanceByUID($select("#balance_uid").value);
  const dst = balanceByUID($select("#to_balance_uid").value);
  if (!src || !dst) return null;
  const from = ($select("#currency").value || src.currency).toUpperCase();
  if (from === dst.currency) return null;
  return { from, to: dst.currency };
}
function setRateLine(text: string) { $("#fx-rate").textContent = text; }
function showManualRate(p: CurrencyPair) {
  const r = formConversionRates(p, $input("#amount").value, $input("#to_amount").value);
  setRateLine(r ? "Rates from your amounts:" : `Enter the amount received in ${p.to}.`);
  $button("#fx-reset").hidden = false;
  updateConversion();
}
// Show/hide the received-amount field and refresh the preview.
function updateFx(immediate?: boolean) {
  const p = fxPair();
  $("#fx-field").hidden = !p;
  clearTimeout(fxTimer);
  if (!p) { fxGen++; renderConversion(null); return; }
  $("#fx-currency").textContent = App.currencyText(p.to);
  if (fxManual) { showManualRate(p); return; }
  $button("#fx-reset").hidden = true;
  const q = fxQuote;
  if (q && q.from === p.from && q.to === p.to && q.day === fxDay()) {
    // Same pair and date as the rate already loaded: convert right away.
    fxGen++;
    applyQuote(p, q);
    return;
  }
  renderConversion(null);
  fxTimer = setTimeout(() => fetchRate(p), immediate ? 0 : 300);
}
function fxDay() { return spentDateInput.value || ""; }
// "ECB" or "currency-api": who published a fetched rate (rate_source / source).
function rateSourceName(src: string | null | undefined) { return src === "currency_api" ? "currency-api" : "ECB"; }
// Fill Received amount from a market quote and refresh both rate lines.
function applyQuote(p: CurrencyPair, q: Quote) {
  const conv = convert($input("#amount").value, currencyScale.get(p.from) ?? 2, q.rate, currencyScale.get(p.to) ?? 2);
  $input("#to_amount").value = conv && !/^0*\.?0*$/.test(conv) ? conv : "";
  setRateLine(`${rateSourceName(q.source)} market rate of ${q.date} (1 ${p.from} = ${q.rate} ${p.to}):`);
  updateConversion();
}
async function fetchRate(p: CurrencyPair) {
  const my = ++fxGen;
  const local = fxDay();
  const q = new URLSearchParams({ from: p.from, to: p.to });
  if (local) q.set("date", local);
  setRateLine("Looking up the exchange rate…");
  try {
    const res = await fetch("/api/exchange-rates?" + q);
    const body: Reply<ExchangeRate> = await res.json().catch(() => ({}));
    if (my !== fxGen || fxManual) return;
    if (!res.ok) {
      $input("#to_amount").value = "";
      renderConversion(null);
      setRateLine((res.status === 422 ? `No market rate for ${p.from} → ${p.to}.` : "The exchange-rate service is unavailable.") + " Enter the amount received.");
      return;
    }
    fxQuote = { from: p.from, to: p.to, rate: body.rate, date: body.date, day: local };
    applyQuote(p, fxQuote);
  } catch (err) {
    if (my === fxGen) setRateLine("Could not load the exchange rate: " + errText(err));
  }
}

// Re-render dropdowns for the selected type, keeping selections when valid.
function applyType(keepFrom?: string, keepTo?: string) {
  const t = currentType();
  $("#balance-label").textContent = SOURCE_LABEL[t];
  $("#balance-hint").textContent = SOURCE_HINT[t];
  fillSelect($select("#balance_uid"), SOURCE_TYPES[t], keepFrom ?? $select("#balance_uid").value);
  const dest = DEST_TYPES[t];
  $("#to-field").hidden = !dest;
  if (dest) {
    $("#to-label").textContent = DEST_LABEL[t] || "To (destination)";
    $("#to-hint").textContent = DEST_HINT[t] ?? "";
  }
  fillCategories(t);
  fillSelect($select("#to_balance_uid"), dest || [], keepTo ?? $select("#to_balance_uid").value);
  $("#foreign-field").hidden = !FOREIGN_TYPES.has(t);
  $("#charges-field").hidden = t !== "repay_debt";
  $("#sale-field").hidden = t !== "asset_sale";
  $("#received-field").hidden = t !== "asset_sale";
  $("#entire-field").hidden = t !== "asset_sale";
  $("#close-field").hidden = t !== "repay_debt";
  // An asset sale starts from the asset: "Asset sold" and the "Entire
  // asset sale" switch come before the principal they fill in.
  // Every other type keeps the destination after the (source) account.
  if (t === "asset_sale") $("#amount-field").before($("#to-field"), $("#entire-field"));
  else $("#balance-field").after($("#to-field"), $("#entire-field"), $("#close-field"));
  // A repayment's (optional) category belongs to its interest and fees,
  // and a sale's to its gain or loss, so it goes after them; that also
  // keeps the fields above from moving when it appears.
  if (t === "repay_debt") $("#charges-field").after($("#category-field"));
  else if (t === "asset_sale") $("#sale-field").after($("#category-field"));
  else $("#to-field").before($("#category-field"));
  $("#category-field").after($("#splits-field"));
  if (!SPLIT_TYPES.has(t)) setSplitting(false);
  $("#amount-label").textContent = t === "repay_debt" || t === "asset_sale" ? "Principal" : splitting ? "Amount (total of the splits)" : "Amount";
  updateChargesTotal();
  syncSale();
  $("#direction-field").hidden = !SERVER_TYPES.has(t);
  updateDirectionHint();
  updateFx();
  updateTitle();
  updatePlanned();
}

// The form's heading names the type (issue #284), so the type menu stays
// hidden until "Change type" opens it.
const EDIT_NOUN: Record<TransactionType, string> = { expense: "expense", income: "income", transfer: "transfer", asset_purchase: "asset purchase", return_on_investment: "return on investment", asset_sale: "asset sale", repay_debt: "debt repayment", balance_adjustment: "balance adjustment", beginning_balance: "beginning balance" };
function updateTitle() {
  const t = currentType();
  if (!editing) { $("#form-title").textContent = NEW_TITLE[t] || "Add a transaction"; return; }
  const e = editing;
  const sign = SERVER_TYPES.has(t) && e.adjustment_direction === "decrease" ? "−" : "";
  $("#form-title").textContent = `Edit ${EDIT_NOUN[t] || "transaction"}: ${sign}${e.amount} ${e.currency}, ${shownTime(e.spent_at)}`;
}
function showTypeField(on: boolean) {
  $("#type-field").hidden = !on;
  $button("#type-change").hidden = on || $select("#type").disabled;
}

// Currency (issue #284): normally the selected account's, shown as text
// under the amount (and beside it); "Change currency" opens the menu.
// The menu also opens when the currency differs from the account's.
let currencyOpen = false;
function syncCurrency() {
  const code = $select("#currency").value;
  const b = balanceByUID($select("#balance_uid").value);
  if (b && code && code !== b.currency) currencyOpen = true;
  $("#currency-field").hidden = !currencyOpen;
  $button("#currency-change").hidden = currencyOpen;
  $("#currency-unit").textContent = code ? App.currencyText(code) : "—";
  $("#currency-source").textContent = currencyOpen ? "" : code
    ? (b ? `In ${b.currency}, the currency of ${b.name}.` : `In ${code}.`)
    : "The currency comes from the account you choose.";
}
function openCurrency() {
  currencyOpen = true;
  syncCurrency();
  $select("#currency")._combo?.input.focus();
}

// Balance adjustments: what the direction does to the selected balance
// (its balance for an asset, its debt for a liability). Beginning
// balances: whether the balance started at or below zero.
function updateDirectionHint() {
  const t = currentType();
  if (!SERVER_TYPES.has(t)) return;
  const b = balanceByUID($select("#balance_uid").value);
  const what = b && LIABILITY.has(b.type) ? "debt" : "balance";
  const down = $select("#adjustment_direction").value === "decrease";
  $("#direction-hint").textContent = t === "beginning_balance"
    ? (down ? `The ${what} started below zero, at minus the amount.` : `The ${what} started at the amount.`)
    : (down ? `Lowers the ${what} by the amount.` : `Raises the ${what} by the amount.`);
}

// Category dropdown: only categories of the selected type; hidden for
// transfers, debt repayments without interest or fees and asset sales
// without a gain or loss (categoryShown). Required for every type not in NO_CATEGORY (the server
// reports a missing one under category_uid).
function fillCategories(t: TransactionType, keep?: string) {
  const sel = $select("#category_uid");
  const want = keep ?? sel.value;
  $("#category-field").hidden = !categoryShown(t) || splitting;
  $button("#split-on").hidden = !SPLIT_TYPES.has(t);
  for (const r of splitRows()) fillSplitCategory($select(".split-category", r), t);
  $("#category-label").textContent = t === "repay_debt" ? "Category of interest & fees (optional)"
    : t === "asset_sale" ? `Category of the ${isLoss() ? "loss" : "gain"} (optional)` : "Category";
  const ct = categoryType(t);
  sel.replaceChildren(Object.assign(document.createElement("option"), { value: "", textContent: "Select a category…" }));
  let n = 0;
  for (const c of allCategories) {
    if (c.type !== ct) continue;
    sel.append(Object.assign(document.createElement("option"), { value: c.uid, textContent: c.name }));
    n++;
  }
  sel.value = want && [...sel.options].some((o) => o.value === want) ? want : "";
  $("#category-hint").textContent = n || !categoryShown(t) ? "" : `No ${ct} categories yet; add one first.`;
}

// ---- Form page: /transactions/new and /transactions/<uid>/edit ------------

// Types a new transaction can have (balance_adjustment is recorded only by
// manual balance edits). /transactions/new without one of these shows the
// type picker first.
const NEW_TYPES = new Set<string>(["expense", "income", "transfer", "asset_purchase", "return_on_investment", "asset_sale", "repay_debt"]);
// Form heading for each type on /transactions/new?type=<type>.
const NEW_TITLE: ByType<string> = { expense: "Add an expense", income: "Add income", transfer: "Add a transfer", asset_purchase: "Add an asset purchase", return_on_investment: "Add a return on investment", asset_sale: "Sell an asset", repay_debt: "Repay a debt" };

// Show the type picker or the form (exactly one).
function showPicker(on: boolean) {
  $("#tx-type-picker").hidden = !on;
  $(".form-head").hidden = on;
  if (on) $("#type-hint").hidden = true;
  form.hidden = on;
}

// ?balance=<uid> on /transactions/new (issue #235: "+ Add transaction" on
// a balance's page): the balance to preselect, if it is a valid uid.
function presetBalanceUID(query: URLSearchParams | undefined) {
  const v = ((query && query.get("balance")) || "").toLowerCase();
  return App.isUUID(v) ? v : "";
}

// Where balance `b` fits for type `t`: "from" (source), "to" (destination)
// or "" (neither). The source wins when both fit (a transfer).
function presetSlot(t: TransactionType, b: Balance | undefined) {
  if (!b) return "";
  if ((SOURCE_TYPES[t] || []).includes(b.type)) return "from";
  if ((DEST_TYPES[t] || []).includes(b.type)) return "to";
  return "";
}

// The type picker carries ?balance= on to the form, and with a balance
// shows only the types that can use it.
async function preparePicker(presetUID: string, my: number) {
  const choices = [...document.querySelectorAll<HTMLAnchorElement>("#tx-type-picker .type-choice")];
  for (const a of choices) {
    const u = new URL(a.getAttribute("href") ?? "", location.origin);
    if (presetUID) u.searchParams.set("balance", presetUID); else u.searchParams.delete("balance");
    a.setAttribute("href", u.pathname + u.search);
    a.hidden = false;
  }
  if (!presetUID) return;
  await loadBalancesList();
  if (my !== gen) return;
  const b = balanceByUID(presetUID);
  if (!b) return; // unknown balance: offer every type, the form just won't preselect it
  for (const a of choices) {
    const t = new URL(a.href, location.origin).searchParams.get("type") as TransactionWriteType;
    a.hidden = !presetSlot(t, b);
  }
}

async function enterForm(params: RouteParams, query?: URLSearchParams) {
  const my = ++gen;
  editing = null;
  const newType = query?.get("type") ?? "";
  const presetUID = params.uid ? "" : presetBalanceUID(query);
  if (!params.uid && !NEW_TYPES.has(newType)) {
    // Step 1 of adding: pick the type, then the form opens with it set.
    showPicker(true);
    await preparePicker(presetUID, my);
    if (my !== gen) return;
    const first = [...document.querySelectorAll<HTMLAnchorElement>("#tx-type-picker .type-choice")].find((a) => !a.hidden);
    if (first) first.focus();
    return;
  }
  showPicker(false);
  form.reset();
  App.clearErrors(form);
  App.hideConflict(conflictBox);
  $button("#delete-btn").hidden = true; // shown once an existing transaction loads
  $button("#confirm-btn").hidden = true;
  setStatus("");
  form.hidden = false;
  $button("#submit-btn").disabled = false;
  $select("#type").disabled = false;
  $("#type-hint").hidden = true;
  showTypeField(false);
  currencyOpen = false;
  $select("#balance_uid").disabled = false;
  $select("#type").value = NEW_TYPES.has(newType) ? newType : "expense";
  $input("#note").value = "";
  $input("#amount").value = "";
  $select("#currency").value = "";
  $input("#to_amount").value = "";
  $input("#foreign_amount").value = "";
  $select("#foreign_currency").value = "";
  $input("#interest_amount").value = "";
  $input("#fee_amount").value = "";
  $input("#gain_loss").value = "";
  $input("#sale_received").value = "";
  saleFrom = "gain";
  $input("#entire_asset_sale").checked = false;
  $input("#close_account").checked = false;
  resetPlanned();
  setSplitting(false);
  Calc.reset(form);
  fxManual = false;
  fxQuote = null;
  renderConversion(null);
  if (!params.uid) {
    $button("#submit-btn").textContent = "Save transaction";
    await Promise.all([loadBalancesList(), loadCategoriesList(), App.fillCurrencySelect($select("#currency"), { mine: true }), App.fillCurrencySelect($select("#foreign_currency"), { mine: true })]);
    if (my !== gen) return;
    // Opened from a balance's page: preselect that balance where it fits
    // this type (it can still be changed). Otherwise the remembered
    // account and currency.
    const pre = balanceByUID(presetUID);
    const slot = presetSlot(currentType(), pre);
    if (pre && slot === "from") {
      applyType(pre.uid, "");
      currencyFromBalance();
    } else {
      applyType("", pre && slot === "to" ? pre.uid : "");
      restoreDefaults();
    }
    setNow();
    if (slot) $select(slot === "from" ? "#balance_uid" : "#to_balance_uid").dispatchEvent(new Event("change"));
    syncCurrency();
    // The amount comes first (issue #284); the account then fills in the
    // currency (issue #137).
    $input("#amount").focus();
    return;
  }
  $("#form-title").textContent = "Edit transaction";
  $button("#submit-btn").textContent = "Save changes";
  form.hidden = true; // until loaded
  let e: Transaction;
  try {
    const [res] = await Promise.all([fetch(`/api/transactions/${params.uid}`), loadBalancesList(), loadCategoriesList(), App.fillCurrencySelect($select("#currency"), { mine: true }), App.fillCurrencySelect($select("#foreign_currency"), { mine: true })]);
    const body: Reply<Transaction> = await res.json().catch(() => ({}));
    if (my !== gen) return;
    if (!res.ok) {
      setStatus(res.status === 404 ? "This transaction does not exist (it may have been deleted)." : body.error || `Could not load transaction (${res.status})`, "bad");
      return;
    }
    e = body;
  } catch (err) {
    if (my === gen) setStatus("Network error: " + errText(err), "bad");
    return;
  }
  editing = e;
  form.hidden = false;
  const isAdj = SERVER_TYPES.has(e.type);
  const isBegin = e.type === "beginning_balance";
  $input("#amount").value = e.amount;
  App.setCurrency($select("#currency"), e.currency);
  $select("#type").value = e.type || "expense";
  // A balance adjustment (recorded by a manual balance edit) or beginning
  // balance (recorded with its balance) can be edited, but it keeps its
  // type; a beginning balance also stays on its balance.
  $select("#type").disabled = isAdj;
  showTypeField(false);
  $("#type-hint").hidden = !isAdj;
  $("#type-hint").textContent = isBegin
    ? "A beginning balance keeps its type and balance. It must not be dated after the balance's other transactions; an earlier transaction moves it back."
    : "A balance adjustment keeps its type.";
  $select("#balance_uid").disabled = isBegin;
  // Deletable from here too (balance adjustments included, issue #194);
  // a beginning balance goes only together with its balance.
  $button("#delete-btn").hidden = isBegin;
  $button("#confirm-btn").hidden = e.status !== "planned";
  if (isAdj) $select("#adjustment_direction").value = e.adjustment_direction === "decrease" ? "decrease" : "increase";
  // Stored conversion: shown as saved; it is kept unless the amount, date
  // or balances change (then the market rate is looked up again) or the
  // received amount is edited (manual).
  fxManual = e.rate_source === "manual";
  $input("#interest_amount").value = e.interest_amount || "";
  $input("#fee_amount").value = e.fee_amount || "";
  $input("#gain_loss").value = e.gain_loss || "";
  saleFrom = "gain";
  $input("#entire_asset_sale").checked = !!e.entire_asset_sale;
  $input("#close_account").checked = !!e.close_account;
  $input(e.status === "planned" && !e.auto_post ? "#manual_post" : "#auto_post").checked = true;
  applyType(e.balance_uid, e.to_balance_uid || "");
  syncCurrency();
  fillCategories(currentType(), e.category_uid || "");
  if (e.splits && e.splits.length) setSplitting(true, e.splits);
  $input("#note").value = e.note || "";
  $input("#foreign_amount").value = e.foreign_amount || "";
  App.setCurrency($select("#foreign_currency"), e.foreign_currency || "");
  // Show the saved instant converted to the device's local time; saving
  // re-stamps it with the device's current offset.
  setSpentAt(new Date(e.spent_at));
  updatePreview();
  if (e.to_amount && e.to_currency) {
    clearTimeout(fxTimer);
    fxGen++;
    $("#fx-field").hidden = false;
    $("#fx-currency").textContent = App.currencyText(e.to_currency);
    $input("#to_amount").value = e.to_amount;
    $button("#fx-reset").hidden = !fxManual;
    setRateLine(fxManual ? "Rates from your amounts:"
      : `${rateSourceName(e.rate_source)} market rate of ${e.rate_date} (1 ${e.currency} = ${e.exchange_rate} ${e.to_currency}); effective rates:`);
    // Saved transaction: show the API's conversion_rates as returned.
    renderConversion(e.conversion_rates);
  }
  loadedForm = JSON.stringify(formPayload());
  $input("#amount").focus();
}

// The request body for the form as it is now.
function formPayload(): TransactionPayload {
  const type = currentType();
  // Sent as shown, even if the time has passed since: a planned transaction
  // may be dated in the past.
  const planned = plannedBox.checked;
  const payload: TransactionPayload = {
    type,
    amount: $input("#amount").value.trim(),
    currency: $select("#currency").value.toUpperCase(),
    balance_uid: $select("#balance_uid").value.trim(),
    spent_at: composedSpentAt() || "",
    status: planned ? "planned" : "posted",
    auto_post: planned && $input("#auto_post").checked,
    note: $input("#note").value.trim(),
  };
  if (DEST_TYPES[type]) payload.to_balance_uid = $select("#to_balance_uid").value.trim();
  if (SERVER_TYPES.has(type)) payload.adjustment_direction = $select("#adjustment_direction").value as AdjustmentDirection;
  if (splitting && SPLIT_TYPES.has(type)) {
    // The server adds the split amounts up into the amount.
    delete payload.amount;
    payload.splits = splitPayload();
  } else if (categoryShown(type) && $select("#category_uid").value) payload.category_uid = $select("#category_uid").value;
  // Interest, fees and the close-account flag of a debt repayment;
  // omitting them on an edit means none / false (PUT is a full replace).
  if (type === "repay_debt") {
    const ia = $input("#interest_amount").value.trim(), fa = $input("#fee_amount").value.trim();
    if (ia) payload.interest_amount = ia;
    if (fa) payload.fee_amount = fa;
    if ($input("#close_account").checked) payload.close_account = true;
  }
  // Gain / loss and the entire-asset flag of an asset sale; omitted on an
  // edit means none / false (PUT is a full replace).
  if (type === "asset_sale") {
    const gl = $input("#gain_loss").value.trim();
    if (gl) payload.gain_loss = gl;
    if ($input("#entire_asset_sale").checked) payload.entire_asset_sale = true;
  }
  // Received amount: sent only when typed by the user; otherwise the server
  // converts with the market rate (and keeps a saved conversion on edit if
  // nothing it depends on changed).
  if (fxPair() && fxManual) payload.to_amount = $input("#to_amount").value.trim();
  // Optional foreign-currency amount (reference only). Sent when either half
  // is filled so the server can report the missing one; omitting both on an
  // edit clears it (PUT is a full replace).
  if (FOREIGN_TYPES.has(type)) {
    const fa = $input("#foreign_amount").value.trim(), fc = $select("#foreign_currency").value.toUpperCase();
    if (fa) payload.foreign_amount = fa;
    if (fc) payload.foreign_currency = fc;
  }
  return payload;
}

async function submitTransaction(ev: SubmitEvent) {
  ev.preventDefault();
  App.clearErrors(form);
  setStatus("");

  const payload = formPayload();
  const isEdit = editing !== null;
  const url = editing ? `/api/transactions/${editing.uid}` : "/api/transactions";
  const btn = $button("#submit-btn");
  btn.disabled = true;
  App.hideConflict(conflictBox);
  try {
    const res = await fetch(url, {
      method: isEdit ? "PUT" : "POST",
      headers: { "Content-Type": "application/json", ...(editing ? App.ifMatch(editing.version) : {}) },
      body: JSON.stringify(payload),
    });
    const body: VersionedReply<Transaction> = await res.json().catch(() => ({}));
    if (editing && res.status === 409 && body.code === "version_conflict") {
      const cur = body.current || {};
      const uid = editing.uid;
      App.showConflict(conflictBox,
        `This transaction was changed after you opened this page (in another tab or by someone else), so your changes were not saved. ` +
        `It is now ${cur.amount} ${cur.currency} (${cur.type}). Reload to see the latest values, then make your change again.`,
        () => enterForm({ uid }));
      setStatus("Not saved: changed elsewhere.", "bad");
      return;
    }
    if (!res.ok) {
      App.showFieldErrors(form, body.fields);
      // Open the hidden menus that have an error to fix.
      if (body.fields && body.fields.type) showTypeField(true);
      if (body.fields && body.fields.currency) { currencyOpen = true; syncCurrency(); }
      let msg = body.error === "validation failed" ? "Please check the highlighted fields." : body.error || `Request failed (${res.status})`;
      if (isEdit && res.status === 404) msg = "This transaction no longer exists (it may have been deleted).";
      setStatus(msg, "bad");
      return;
    }
    if (!isEdit && payload.type === "expense") rememberDefaults(payload.currency, payload.balance_uid);
    const what = `${body.amount} ${body.currency} (${TYPE_LABEL[body.type] || body.type})`;
    App.setFlash("transactions", body.status === "planned"
      ? `Saved as planned: ${what}, ${shownTime(body.spent_at)}. It is listed under Planned until ${body.auto_post ? "it is posted" : "you confirm it"}.`
      : `${editing?.status === "planned" ? "Recorded" : isEdit ? "Updated" : "Saved"} ${what}.`, body.uid,
    body.status === "planned" ? App.link("Show planned", PLANNED_LIST) : undefined);
    editing = null;
    App.returnToList(LIST, App.BALANCE_PAGE_RE);
  } catch (err) {
    setStatus("Network error: " + errText(err), "bad");
  } finally {
    btn.disabled = false;
  }
}

function cancelForm() { App.returnToList(LIST, App.BALANCE_PAGE_RE); }

// Delete the transaction being edited (Delete on the edit page).
async function deleteFromForm() {
  const e = editing;
  if (!e) return;
  const acct = accountText(e) || "unknown account";
  const revert = e.type === "balance_adjustment"
    ? `\n\nThis balance adjustment ${e.adjustment_direction === "decrease" ? "lowered" : "raised"} ${acct}; deleting it reverts that change.` : "";
  if (!confirm(`Delete ${e.amount} ${e.currency} (${acct}) at ${shownTime(e.spent_at)}?${revert}`)) return;
  const btn = $button("#delete-btn");
  btn.disabled = true;
  setStatus("");
  try {
    const res = await fetch(`/api/transactions/${encodeURIComponent(e.uid)}`, { method: "DELETE", headers: App.ifMatch(e.version) });
    if (res.status === 409) {
      App.showConflict(conflictBox,
        "This transaction was changed after you opened this page (in another tab or by someone else), so it was not deleted. Reload to see the latest values, then delete again if you still want to.",
        () => enterForm({ uid: e.uid }));
      setStatus("Not deleted: changed elsewhere.", "bad");
      return;
    }
    if (!res.ok && res.status !== 404) {
      setStatus(`Delete failed (${res.status})`, "bad");
      return;
    }
    App.setFlash("transactions", `Deleted ${e.amount} ${e.currency} (${TYPE_LABEL[e.type] || e.type}).`);
    editing = null;
    App.returnToList(LIST, App.BALANCE_PAGE_RE);
  } catch (err) {
    setStatus("Network error: " + errText(err), "bad");
  } finally {
    btn.disabled = false;
  }
}

// ---- Confirm a planned transaction ----------------------------------------
// The dialog asks for the day it happened, then POST .../confirm posts it.
// A refusal is shown in the dialog, which stays open for another try.

interface Confirming {
  tx: Transaction;
  /** It is posted (body: as saved). */
  done: (body: Transaction) => void;
  /** It changed (409) or was deleted (404) meanwhile: nothing was posted. */
  gone: (status: number) => void;
}

const confirmDialog = $<HTMLDialogElement>("#confirm-dialog");
const confirmDate = $input("#confirm-date");
const confirmError = $("#confirm-error");
let confirming: Confirming | null = null; // while the dialog is open
let confirmBusy = false;

function openConfirm(c: Confirming) {
  const e = c.tx;
  confirming = c;
  $("#confirm-msg").textContent = [`${fmtAmount(e.amount)} ${e.currency} (${TYPE_LABEL[e.type] || e.type})`, accountText(e), e.note && `“${e.note}”`].filter(Boolean).join(" · ")
    + `, planned for ${shownTime(e.spent_at)}.`;
  $("#confirm-note").textContent = "The balances move when you confirm."
    + (e.to_amount && e.rate_source !== "manual" ? " The market rate is looked up again for this date." : "");
  // The planned day, or today while that is still to come.
  const now = new Date(), planned = new Date(e.spent_at);
  confirmDate.max = toDateValue(now);
  confirmDate.value = toDateValue(planned > now ? now : planned);
  confirmError.hidden = true;
  showConfirmTime();
  confirmDialog.showModal();
  confirmDate.focus();
}

// When it happened, for the chosen day: the planned time on the planned day,
// the current time today, else the planned time of day. omit: what the server
// uses by itself when spent_at is left out. null: no day, or a future one.
function confirmTime(e: Transaction): { at: Date; omit: boolean } | null {
  const day = confirmDate.value;
  const now = new Date(), planned = new Date(e.spent_at), today = toDateValue(now);
  if (day === toDateValue(planned) && planned <= now) return { at: planned, omit: true };
  if (day === today) return { at: now, omit: planned > now };
  const at = parseLocalInput(day, toTimeValue(planned));
  return at && day < today ? { at, omit: false } : null;
}

function showConfirmTime() {
  const t = confirming && confirmTime(confirming.tx);
  $("#confirm-when").textContent = t ? `Will be recorded as ${shownTime(t.at.toISOString())}.` : "Choose today or an earlier day.";
}

function closeConfirm() {
  confirming = null;
  if (confirmDialog.open) confirmDialog.close();
}

async function submitConfirm(ev: SubmitEvent) {
  ev.preventDefault();
  const c = confirming;
  if (!c || confirmBusy) return;
  const fail = (text: string) => { confirmError.textContent = text; confirmError.hidden = false; };
  const t = confirmTime(c.tx);
  if (!t) {
    fail("Choose today or an earlier day.");
    confirmDate.focus();
    return;
  }
  const btn = $button("#confirm-submit"), cancel = $button("#confirm-cancel");
  const busy = (on: boolean) => { confirmBusy = btn.disabled = cancel.disabled = on; };
  confirmError.hidden = true;
  busy(true);
  let res: Response, body: VersionedReply<Transaction>;
  try {
    res = await fetch(`/api/transactions/${encodeURIComponent(c.tx.uid)}/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json", ...App.ifMatch(c.tx.version) },
      body: JSON.stringify(t.omit ? {} : { spent_at: toRFC3339(t.at) }),
    });
    body = await res.json().catch(() => ({}));
  } catch (err) {
    busy(false);
    fail("Network error: " + errText(err));
    btn.focus();
    return;
  }
  busy(false);
  if (confirming !== c) { // closed meanwhile (Back): only bring the list up to date
    if (!$("#view-transactions").hidden) refreshList();
    return;
  }
  if (res.ok) {
    closeConfirm();
    c.done(body);
  } else if (res.status === 404 || body.code === "version_conflict") {
    closeConfirm();
    c.gone(res.status);
  } else if (res.status === 401) {
    closeConfirm(); // the Log in page is shown
  } else {
    const why = Object.values(body.fields || {}).join("; ") || body.error || `the request failed (${res.status})`;
    fail(`Not confirmed, it is still planned: ${why}`);
    btn.focus();
  }
}

const confirmedText = (e: Transaction) =>
  `Confirmed ${fmtAmount(e.amount)} ${e.currency} (${TYPE_LABEL[e.type] || e.type}), ${shownTime(e.spent_at)}. It is now under Recorded.`;

function confirmFromList(e: Transaction) {
  // The row is gone afterwards, so the message takes the focus.
  const say = (text: string, bad: boolean) => {
    const box = $("#flash-transactions");
    box.textContent = text;
    box.className = bad ? "flash bad" : "flash";
    box.hidden = false;
    box.focus();
    refreshList();
  };
  openConfirm({
    tx: e,
    done: (body) => say(confirmedText(body), false),
    gone: (status) => say(status === 404
      ? `Not confirmed: ${e.amount} ${e.currency} no longer exists (it may have been deleted).`
      : `Not confirmed: ${e.amount} ${e.currency} was changed after this list was loaded (in another tab or by someone else). The list now shows the latest values; check them, then confirm again.`, true),
  });
}

function confirmFromForm() {
  const e = editing;
  if (!e) return;
  App.hideConflict(conflictBox);
  // Confirm posts what is saved, so it must not pass over changes made here.
  if (JSON.stringify(formPayload()) !== loadedForm) {
    setStatus("Not confirmed: this page has unsaved changes. Save them first, then confirm.", "bad");
    return;
  }
  setStatus("");
  openConfirm({
    tx: e,
    done: (body) => {
      App.setFlash("transactions", confirmedText(body), body.uid);
      editing = null;
      App.returnToList(LIST, App.BALANCE_PAGE_RE);
    },
    gone: (status) => {
      if (status === 404) {
        setStatus("This transaction no longer exists (it may have been deleted).", "bad");
        return;
      }
      App.showConflict(conflictBox,
        "This transaction was changed after you opened this page (in another tab or by someone else), so it was not confirmed. Reload to see the latest values, then confirm again if you still want to.",
        () => enterForm({ uid: e.uid }));
      setStatus("Not confirmed: changed elsewhere.", "bad");
    },
  });
}

// ---- List page: /transactions ---------------------------------------------
// It shows recorded transactions, or planned ones with ?status=planned: those
// are all loaded, soonest first, so the ones past their date are on top.

function filterParams() {
  const params = new URLSearchParams();
  const from = $input("#filter-from").value;
  const to = $input("#filter-to").value;
  // Date filters are whole days in this device's time zone.
  App.setDateRange(params, from, to);
  if ($select("#filter-type").value) params.set("type", $select("#filter-type").value);
  const q = $input("#filter-q").value.trim();
  if (q) params.set("q", q);
  if (plannedView) params.set("status", "planned");
  return params;
}

function formatMinor(minor: bigint, scale: number) {
  let s = minor.toString();
  if (scale > 0) {
    s = s.padStart(scale + 1, "0");
    s = s.slice(0, -scale) + "." + s.slice(-scale);
  }
  return s;
}

// Per-currency totals of the shown rows, exact via BigInt minor units.
// Expenses and income are summed separately (returns on investment count as
// income; the interest and fees of a debt repayment count as spent; the
// gain of an asset sale as received and its loss as spent); transfers,
// asset purchases, the principal of debt repayments and asset sales, and
// balance adjustments (manual corrections, not spending or income) and
// beginning balances are excluded.
// How a transaction counts towards the Spent/Received totals:
// {kind: "expense"|"income", v: minor units (BigInt), scale}, or null.
// Transfers, asset purchases, the principal of debt repayments and asset
// sales, balance adjustments and beginning balances don't count.
function totalPart(e: Transaction): { kind: CategoryType; v: bigint; scale: number } | null {
  const t = e.type || "expense";
  const gl = t === "asset_sale" ? BigInt(e.gain_loss_minor || 0) : 0n;
  const kind = t === "return_on_investment" ? "income" : t === "repay_debt" ? "expense"
    : t === "asset_sale" ? (gl < 0n ? "expense" : "income") : t;
  if (kind !== "expense" && kind !== "income") return null;
  const v = t === "repay_debt" ? BigInt(e.interest_amount_minor || 0) + BigInt(e.fee_amount_minor || 0)
    : t === "asset_sale" ? (gl < 0n ? -gl : gl) : BigInt(e.amount_minor);
  if ((t === "repay_debt" || t === "asset_sale") && !v) return null;
  return { kind, v, scale: (e.amount.split(".")[1] || "").length };
}

function renderTotals(items: Transaction[]) {
  const sums = new Map<string, { scale: number; expense: bigint; income: bigint }>(); // by currency
  for (const e of items) {
    const p = totalPart(e);
    if (!p) continue;
    const cur = sums.get(e.currency) || { scale: p.scale, expense: 0n, income: 0n };
    cur[p.kind] += p.v;
    sums.set(e.currency, cur);
  }
  // One line per currency: "🇹🇭 THB  Spent 8,680.00  Received 66,200.00".
  totalsEl.replaceChildren();
  if (!sums.size) return;
  const title = document.createElement("div");
  title.className = "totals-title";
  title.textContent = plannedView ? "Planned totals, not recorded yet" : "Totals of the loaded rows";
  title.title = "Transfers, asset purchases, the principal of debt repayments and asset sales, balance adjustments and beginning balances are excluded; returns on investment and asset sale gains count as received, debt interest and fees and asset sale losses as spent.";
  totalsEl.append(title);
  for (const [code, { scale, expense, income }] of sums) {
    const row = document.createElement("div");
    row.className = "totals-row";
    const cur = document.createElement("span");
    cur.className = "totals-cur";
    cur.textContent = App.currencyText(code);
    row.append(cur);
    for (const [label, v, sign] of [[plannedView ? "Planned spending" : "Spent", expense, "−"], [plannedView ? "Planned income" : "Received", income, "+"]] as const) {
      const item = document.createElement("span");
      item.className = "totals-item";
      const l = document.createElement("span");
      l.className = "muted";
      l.textContent = label + " ";
      const n = document.createElement("strong");
      if (sign === "+" && v) n.className = "amt-income";
      n.textContent = (v ? sign : "") + fmtAmount(formatMinor(v, scale));
      item.append(l, n);
      row.append(item);
    }
    totalsEl.append(row);
  }
}

// Category name for a transaction, looked up client-side by category_uid
// (transactions carry only the uid).
function categoryName(uid: string | null) {
  if (!uid) return "";
  const c = allCategories.find((x) => x.uid === uid);
  return c ? c.name : "(unknown category)";
}
// Category column text: the category, or a split transaction's categories
// (each once, in order), e.g. "Groceries + Household".
function categoryText(e: Transaction) {
  if (!e.splits || !e.splits.length) return categoryName(e.category_uid);
  return [...new Set(e.splits.map((sp) => categoryName(sp.category_uid)))].join(" + ");
}

// Refetched every time the form opens, so amounts reflect the latest saves.
async function loadBalancesList() {
  const list = await App.loadCurrencies();
  currencyScale = new Map(list.flatMap((c): [string, number][] => (c.scale !== undefined && Number.isInteger(c.scale) ? [[c.code, c.scale]] : [])));
  try {
    // Hidden ones too: an edited transaction may use one (fillSelect keeps
    // them out of the choices otherwise).
    const res = await fetch("/api/balances?include_hidden=true");
    const body: BalanceList = await res.json();
    if (res.ok) allBalances = body.balances || [];
  } catch (_) { /* keep previous list */ }
}

async function loadCategoriesList() {
  try {
    const res = await fetch("/api/categories");
    const body: CategoryList = await res.json();
    if (res.ok) allCategories = body.categories || [];
  } catch (_) { /* keep previous list */ }
}

// Filters live in the URL (?from=YYYY-MM-DD&to=YYYY-MM-DD) so they survive
// add/edit round trips, reloads and the back button. Without a range in the
// URL the list shows the date range last applied on any transaction list
// (within 24 hours), else the current month (issue #183).
// Planned transactions are usually after that range, so their view shows all
// dates unless its URL has a range, and does not change the remembered one.
async function enterList(_params: RouteParams, query: URLSearchParams) {
  clearTimeout(searchTimer);
  showView(query.get("status") === "planned");
  const range = plannedView && !query.has("from") && !query.has("to") ? { from: "", to: "" } : App.dateFilter(query);
  $input("#filter-from").value = range.from;
  $input("#filter-to").value = range.to;
  const ft = query.get("type") || "";
  $select("#filter-type").value = [...$select("#filter-type").options].some((o) => o.value === ft && !o.disabled) ? ft : "";
  $input("#filter-q").value = query.get("q") || "";
  const highlight = App.takeFlash("transactions");
  if (plannedView) $("#flash-transactions").querySelector("a")?.remove(); // "Show planned"
  updateViewLinks();
  loadPastCount();
  await loadTransactions(highlight);
}

// Switch the list between recorded and planned. The rows of the other view go
// at once, so they are never shown under the wrong name.
function showView(planned: boolean) {
  if (planned !== plannedView) {
    renderRows([], null, true);
    totalsEl.replaceChildren();
    loaded = [];
    nextCursor = null;
  }
  plannedView = planned;
  for (const [id, on] of [["#tx-recorded", !planned], ["#tx-planned", planned]] as const) {
    $(id).classList.toggle("active", on);
    if (on) $(id).setAttribute("aria-current", "page"); else $(id).removeAttribute("aria-current");
  }
  $("#tx-posting-head").hidden = !planned;
  // Types recorded by the server can't be planned.
  for (const o of $select("#filter-type").options) {
    if (SERVER_TYPES.has(o.value as TransactionType)) o.hidden = o.disabled = planned;
  }
}

// The other view keeps the search and the type; the dates belong to each view.
function updateViewLinks() {
  const q = $input("#filter-q").value.trim(), type = $select("#filter-type").value;
  const href = (planned: boolean) => {
    const p = new URLSearchParams();
    if (planned) p.set("status", "planned");
    if (type && !(planned && SERVER_TYPES.has(type as TransactionType))) p.set("type", type);
    if (q) p.set("q", q);
    return LIST + (p.toString() && "?" + p);
  };
  $link("#tx-recorded").href = href(false);
  $link("#tx-planned").href = href(true);
}

// How many planned transactions are past their date, on the Planned link of
// both views, whatever the filters. Without it the list works the same.
let pastGen = 0;
async function loadPastCount() {
  const my = ++pastGen;
  let n = 0;
  try {
    const { res, body } = await fetchAll(new URLSearchParams({ status: "planned", to: new Date().toISOString() }), () => my === pastGen);
    if (res.ok) n = body.transactions.length;
  } catch (_) { /* no count */ }
  if (my !== pastGen) return;
  const badge = $("#tx-past");
  badge.textContent = n === 1 ? "1 past its date" : `${n} past their date`;
  badge.hidden = n === 0;
}

function refreshList() {
  loadPastCount();
  return loadTransactions();
}

function applyFilters() {
  if (!plannedView) App.rememberDateFilter($input("#filter-from").value, $input("#filter-to").value);
  const q = new URLSearchParams();
  if (plannedView) q.set("status", "planned");
  if ($input("#filter-from").value) q.set("from", $input("#filter-from").value);
  if ($input("#filter-to").value) q.set("to", $input("#filter-to").value);
  if ($select("#filter-type").value) q.set("type", $select("#filter-type").value);
  if ($input("#filter-q").value.trim()) q.set("q", $input("#filter-q").value.trim());
  App.replaceQuery(q.toString());
  updateViewLinks();
  $("#flash-transactions").hidden = true;
  loadTransactions();
}

// The sign of a transaction's amount in the list (issue #280): − for money
// out, + for money in, none when money only moves between balances. A
// beginning balance is a starting point, so it has a sign only when it is
// below zero; an adjustment keeps its sign, the only thing that says which
// way it went. Zero has no sign.
function amountSign(t: TransactionType, e: Transaction): string {
  if (App.isZero(e.amount)) return "";
  switch (t) {
    case "expense": return "−";
    case "income": case "return_on_investment": return "+";
    case "balance_adjustment": return e.adjustment_direction === "decrease" ? "−" : "+";
    case "beginning_balance": return e.adjustment_direction === "decrease" ? "−" : "";
    default: return "";
  }
}

// How a planned row becomes recorded, and in words when its date has passed.
function postingCell(e: Transaction) {
  const td = cell("", "posting");
  const how = document.createElement("span");
  how.textContent = e.auto_post ? "Automatic" : "Manual";
  how.title = e.auto_post ? "Recorded by itself on its date" : "Stays planned until you confirm it";
  td.append(how);
  if (new Date(e.spent_at).getTime() <= Date.now()) {
    const mark = document.createElement("span");
    mark.className = e.auto_post ? "badge past-due" : "badge over";
    mark.textContent = e.auto_post ? "Due, not posted yet" : "Overdue, confirm it";
    td.append(" ", mark);
  }
  return td;
}

// One list row, with an Edit/Share menu (balance adjustments too); a planned
// one can also be confirmed there.
function transactionRow(e: Transaction, highlightUID?: string | null) {
  const tr = document.createElement("tr");
  tr.dataset.uid = String(e.uid);
  const planned = e.status === "planned";
  if (highlightUID && e.uid === highlightUID) tr.classList.add("just-saved");
  // The date is in the day heading; the full date and time on hover.
  const timeTd = cell(App.fmtTime(e.spent_at), "time");
  timeTd.title = shownTime(e.spent_at);
  const t = e.type || "expense";
  const isAdj = SERVER_TYPES.has(t);
  const isBegin = t === "beginning_balance";
  const typeTd = cell(TYPE_LABEL[t] || t, "type type-" + t);
  const acctTd = cell(accountText(e));
  const fxRow = e.to_amount && e.to_currency;
  const amountTd = cell(fxRow ? "" : amountSign(t, e) + fmtAmount(e.amount), "num amt-" + t);
  if (isAdj) tr.classList.add("setup-row");
  if (fxRow) {
    // "1,000.00 THB" / "→ 39.70 SGD" (each kept on one line, may wrap
    // between them), then both rates from the API's conversion_rates.
    amountTd.classList.add("fx");
    const amounts = document.createElement("div");
    amounts.className = "fx-amounts";
    for (const text of [`${fmtAmount(e.amount)} ${e.currency}`, `→ ${fmtAmount(e.to_amount)} ${e.to_currency}`]) {
      const part = document.createElement("span");
      part.textContent = text;
      amounts.append(part);
    }
    amountTd.append(amounts);
    const lines = conversionLines(e.conversion_rates);
    if (lines.length) {
      const box = document.createElement("div");
      box.className = "fx-rates";
      for (const l of lines) {
        const line = document.createElement("span");
        line.textContent = l.text;
        box.append(line);
      }
      if (planned && e.rate_source !== "manual") box.append(Object.assign(document.createElement("span"), { textContent: "estimate" }));
      amountTd.append(box);
    }
    amountTd.title = [
      e.rate_source === "manual" ? "Amount received entered by hand"
        : e.rate_source === "currency_api" ? `Rate of ${e.rate_date} from the currency-api: 1 ${e.currency} = ${e.exchange_rate} ${e.to_currency}`
        : `ECB rate of ${e.rate_date} via Frankfurter: 1 ${e.currency} = ${e.exchange_rate} ${e.to_currency}`,
      ...lines.map((l) => l.full),
    ].join("\n");
  }
  if (e.foreign_amount && e.foreign_currency) {
    // Reference only: shown under the amount, not part of any total.
    const fa = document.createElement("span");
    fa.className = "foreign-amt";
    fa.textContent = `${fmtAmount(e.foreign_amount)} ${e.foreign_currency}`;
    fa.title = `Foreign currency amount (for reference; not counted in balances or totals): ${e.foreign_amount} ${e.foreign_currency}`;
    amountTd.append(fa);
  }
  if (e.interest_amount || e.fee_amount) {
    // Debt repayment charges: paid on top of the principal (amount).
    const parts: string[] = [];
    if (e.interest_amount) parts.push(`${fmtAmount(e.interest_amount)} interest`);
    if (e.fee_amount) parts.push(`${fmtAmount(e.fee_amount)} fees`);
    const ch = document.createElement("span");
    ch.className = "foreign-amt";
    ch.textContent = "+ " + parts.join(" + ");
    ch.title = `Principal ${e.amount} ${e.currency}, paid on top: ${parts.join(", ")} (counted as spent)`;
    amountTd.append(ch);
  }
  if (e.close_account) {
    const cl = document.createElement("span");
    cl.className = "foreign-amt";
    cl.textContent = planned ? "closes the account" : "account closed";
    cl.title = `Last repayment: the card or loan ${planned ? "will be" : "was"} closed (hidden from balances)`;
    amountTd.append(cl);
  }
  if (e.gain_loss || e.entire_asset_sale) {
    // Asset sale: the principal is the amount; the gain or loss changes
    // what the account received.
    const loss = String(e.gain_loss || "").startsWith("-");
    const parts: string[] = [];
    if (e.gain_loss) parts.push(`${loss ? "−" : "+"} ${fmtAmount(String(e.gain_loss).replace(/^-/, ""))} ${loss ? "loss" : "gain"}`);
    if (e.entire_asset_sale) parts.push("entire asset");
    const gl = document.createElement("span");
    gl.className = "foreign-amt";
    gl.textContent = parts.join(", ");
    gl.title = `Principal ${e.amount} ${e.currency}` + (e.gain_loss ? `, ${loss ? "loss" : "gain"} ${String(e.gain_loss).replace(/^-/, "")} (counted as ${loss ? "spent" : "received"})` : "") +
      (e.entire_asset_sale ? "; the whole asset was sold" : "");
    amountTd.append(gl);
  }
  if (isAdj) {
    amountTd.title = isBegin
      ? `Beginning balance: the balance started at ${e.adjustment_direction === "decrease" ? "−" : ""}${e.amount} ${e.currency}`
      : `Manual balance edit: ${e.adjustment_direction === "decrease" ? "decreased" : "increased"} by ${e.amount} ${e.currency}`;
  }
  if (fxRow) tr.classList.add("fx-row");
  acctTd.classList.add("acct");
  tr.append(timeTd, typeTd, amountTd, cell(fxRow ? `${App.currencyText(e.currency)} → ${App.currencyText(e.to_currency ?? "")}` : App.currencyText(e.currency), "cur"), acctTd, cell(categoryText(e), "cat"), cell(e.note || "", "note"));
  if (plannedView) tr.append(postingCell(e));
  const actions = document.createElement("td");
  actions.className = "actions-cell";
  // One actions menu (issue #276); Delete is on the edit page.
  actions.append(App.rowMenu({
    editHref: `/transactions/${encodeURIComponent(e.uid)}/edit`,
    shareInfo: () => shareInfo(e),
    label: `Actions for ${e.amount} ${e.currency}${e.note ? ", " + e.note : ""}`,
    onConfirm: planned ? () => confirmFromList(e) : undefined,
  }));
  tr.append(actions);
  return tr;
}

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
// "Sat 20 Dec", with the year when it isn't the current one.
function dayLabel(d: Date) {
  const [dd, mon, yyyy] = App.fmtDate(d).split(" ");
  const label = `${WEEKDAYS[d.getDay()]} ${Number(dd)} ${mon}`;
  return d.getFullYear() === new Date().getFullYear() ? label : `${label} ${yyyy}`;
}

// A day's <tbody> and its heading row: the date over Time and Type, the
// day's spent total over Amount and Currency (one line per currency).
function dayGroup(key: string, d: Date): DayGroup {
  const body = document.createElement("tbody");
  body.className = "day";
  const head = document.createElement("tr");
  head.className = "day-head";
  const th = document.createElement("th");
  th.scope = "rowgroup";
  th.colSpan = 2;
  if (key) {
    const time = document.createElement("time");
    time.dateTime = key;
    time.textContent = dayLabel(d);
    th.append(time);
  } else {
    th.textContent = "Unknown date";
  }
  const spentTd = cell("", "num day-spent");
  const curTd = cell("", "day-cur");
  const rest = cell("", "day-rest");
  rest.colSpan = plannedView ? 5 : 4;
  head.append(th, spentTd, curTd, rest);
  body.append(head);
  return { body, items: [], spentTd, curTd };
}

// Fill in a day's spent total from its loaded rows.
function fillDaySpent(g: DayGroup) {
  const sums = new Map<string, { scale: number; v: bigint }>(); // by currency
  for (const e of g.items) {
    const p = totalPart(e);
    if (!p || p.kind !== "expense") continue;
    const cur = sums.get(e.currency) || { scale: p.scale, v: 0n };
    cur.v += p.v;
    sums.set(e.currency, cur);
  }
  const amounts: HTMLElement[] = [], codes: HTMLElement[] = [];
  for (const [code, { scale, v }] of sums) {
    const a = document.createElement("span");
    a.textContent = (v ? "−" : "") + fmtAmount(formatMinor(v, scale));
    const c = document.createElement("span");
    c.textContent = App.currencyText(code);
    amounts.push(a);
    codes.push(c);
  }
  if (amounts.length) {
    const label = document.createElement("span");
    label.className = "day-spent-label";
    label.textContent = plannedView ? "Planned" : "Spent";
    amounts[0].prepend(label, " ");
  }
  g.spentTd.replaceChildren(...amounts);
  g.curTd.replaceChildren(...codes);
  g.spentTd.title = amounts.length ? `${plannedView ? "Planned spending" : "Spent"} on this day in the loaded rows: expenses, debt interest and fees, and asset sale losses` : "";
}

// Put rows into their day groups; reset starts the list over. The list is
// newest first, so a later page can continue the last day.
function renderRows(items: Transaction[], highlightUID: string | null | undefined, reset: boolean) {
  if (reset) {
    for (const b of [...txTable.tBodies]) b.remove();
    dayGroups = new Map();
  }
  const touched = new Set<DayGroup>();
  for (const e of items) {
    const d = new Date(e.spent_at);
    const key = isNaN(d.getTime()) ? "" : toDateValue(d);
    let g = dayGroups.get(key);
    if (!g) {
      g = dayGroup(key, d);
      dayGroups.set(key, g);
      txTable.append(g.body);
    }
    g.items.push(e);
    g.body.append(transactionRow(e, highlightUID));
    touched.add(g);
  }
  for (const g of touched) fillDaySpent(g);
}

// What the Share button (issue #247) hands over for a transaction.
function shareInfo(e: Transaction): ShareInfo {
  const sign = e.type === "balance_adjustment" || e.type === "beginning_balance"
    ? (e.adjustment_direction === "decrease" ? "−" : "+") : "";
  const parts = [`${sign}${e.amount} ${e.currency}`, shownTime(e.spent_at)];
  const acct = accountText(e);
  if (acct) parts.push(acct);
  const cat = categoryName(e.category_uid);
  if (cat) parts.push(cat);
  if (e.note) parts.push(`“${e.note}”`);
  const uid = encodeURIComponent(e.uid);
  return {
    summary: `${e.status === "planned" ? "Planned " : ""}${TYPE_LABEL[e.type] || e.type} transaction: ${parts.join(" · ")}`,
    kind: "Transaction", uid: e.uid,
    api: `/api/transactions/${uid}`, mcp: "get_transaction",
    url: `${location.origin}/transactions/${uid}/edit`,
  };
}

// GET one page of the list with the current filters; cursor = null for
// the first page.
async function fetchPage(cursor: string | null): Promise<{ res: Response; body: Reply<TransactionList> }> {
  const params = filterParams();
  params.set("limit", String(PAGE_SIZE));
  if (cursor) params.set("cursor", cursor);
  const res = await fetch("/api/transactions?" + params);
  return { res, body: await res.json() };
}

// GET every page of a list. It stops early once wanted() says that the result
// will be dropped.
async function fetchAll(params: URLSearchParams, wanted: () => boolean): Promise<{ res: Response; body: Reply<TransactionList> }> {
  params.set("limit", "1000");
  const all: Transaction[] = [];
  for (;;) {
    const res = await fetch("/api/transactions?" + params);
    const body: Reply<TransactionList> = await res.json();
    if (!res.ok) return { res, body };
    all.push(...body.transactions);
    if (!body.next_cursor || !wanted()) return { res, body: { ...body, transactions: all, count: all.length } };
    params.set("cursor", body.next_cursor);
  }
}

// All planned rows, soonest first (the API lists newest first).
async function fetchPlanned(my: number) {
  const reply = await fetchAll(filterParams(), () => my === gen);
  if (reply.res.ok) reply.body.transactions.reverse().sort((a, b) => Date.parse(a.spent_at) - Date.parse(b.spent_at));
  return reply;
}

// Whether the account has any recorded transaction, whatever the filters.
// When that can't be told, assume it has: the list must not say that there is
// no data when there may be some.
async function hasTransactions(): Promise<boolean> {
  try {
    const res = await fetch("/api/transactions?limit=1");
    const body: Reply<TransactionList> = await res.json();
    return !res.ok || body.transactions.length > 0;
  } catch (_) { return true; }
}

// Why the recorded list is empty although the account has transactions: the
// type and dates that nothing matches (issue #395).
function noMatchText(): string {
  const from = $input("#filter-from").value, to = $input("#filter-to").value;
  const type = $select("#filter-type").value as TransactionType | "";
  const dates = from && to ? (from === to ? ` on ${App.fmtDay(from)}` : ` from ${App.fmtDay(from)} to ${App.fmtDay(to)}`)
    : from ? ` since ${App.fmtDay(from)}` : to ? ` until ${App.fmtDay(to)}` : "";
  return `No ${type ? TYPE_LABEL[type] + " " : ""}transactions${dates}.`;
}

// noneYet: the account has no recorded transactions at all.
function showListState(noneYet = false) {
  const searching = $input("#filter-q").value.trim() !== "";
  if (loaded.length === 0 && plannedView && !searching) {
    listStatus.textContent = $input("#filter-from").value || $input("#filter-to").value || $select("#filter-type").value
      ? "No planned transactions match these filters."
      : "Nothing planned. To plan a transaction, add one with a date that is still to come.";
  } else if (loaded.length === 0) {
    // Explain what search looks at, now the placeholder no longer does (issue #283).
    listStatus.textContent = searching
      ? `No ${plannedView ? "planned " : ""}transactions match the search. Every word must appear in the note, a balance name, the category, the type, a currency or the import reference; a number also matches the amount. Try fewer words or a wider date range.`
      : noneYet ? "No transactions yet." : noMatchText();
    allDatesBtn.hidden = plannedView || searching || noneYet || !($input("#filter-from").value || $input("#filter-to").value);
  } else if (plannedView) {
    listStatus.textContent = `${loaded.length} planned transaction${loaded.length === 1 ? "" : "s"}, soonest first.`;
  } else if (nextCursor) {
    listStatus.textContent = `Showing the ${loaded.length} most recent transactions, newest first.`;
  } else {
    listStatus.textContent = `${loaded.length} transaction${loaded.length === 1 ? "" : "s"}, newest first.`;
  }
  loadMoreBtn.hidden = !nextCursor;
  loadMoreBtn.disabled = false;
  loadMoreBtn.textContent = "Load more";
  renderTotals(loaded);
}

async function loadTransactions(highlightUID?: string | null) {
  const my = ++gen;
  listStatus.textContent = "Loading…";
  loadMoreBtn.hidden = true;
  allDatesBtn.hidden = true;
  try {
    const [{ res, body }] = await Promise.all([
      plannedView ? fetchPlanned(my) : fetchPage(null),
      loadCategoriesList(),
      App.loadCurrencies(), // cached; flags for the Currency column
    ]);
    if (my !== gen) return;
    if (!res.ok) {
      listStatus.textContent = body.error + (body.fields ? ": " + Object.values(body.fields).join("; ") : "");
      return;
    }
    renderRows(body.transactions, highlightUID, true);
    loaded = body.transactions.slice();
    nextCursor = body.next_cursor || null;
    const noneYet = !plannedView && loaded.length === 0 && !(await hasTransactions());
    if (my !== gen) return;
    showListState(noneYet);
  } catch (err) {
    if (my === gen) listStatus.textContent = "Failed to load transactions: " + errText(err);
  }
}

// Appends the next page. A filter change or reload meanwhile (gen moved
// on) discards the result.
async function loadMore() {
  if (!nextCursor) return;
  const my = gen;
  loadMoreBtn.disabled = true;
  loadMoreBtn.textContent = "Loading…";
  try {
    const { res, body } = await fetchPage(nextCursor);
    if (my !== gen) return;
    if (!res.ok) {
      listStatus.textContent = body.error + (body.fields ? ": " + Object.values(body.fields).join("; ") : "");
      loadMoreBtn.disabled = false;
      loadMoreBtn.textContent = "Load more";
      return;
    }
    renderRows(body.transactions, null, false);
    loaded = loaded.concat(body.transactions);
    nextCursor = body.next_cursor || null;
    showListState();
  } catch (err) {
    if (my !== gen) return;
    listStatus.textContent = "Failed to load more transactions: " + errText(err);
    loadMoreBtn.disabled = false;
    loadMoreBtn.textContent = "Load more";
  }
}
loadMoreBtn.addEventListener("click", loadMore);

// ---- Init ----------------------------------------------------------------

// Searchable dropdowns (issue #24); the Type select stays a plain select.
Combobox.enhance($select("#balance_uid"));
Combobox.enhance($select("#to_balance_uid"));
Combobox.enhance($select("#category_uid"));
Combobox.enhance($select("#currency")); // issue #25; search matches code and name
Combobox.enhance($select("#foreign_currency"), { clearable: true });

// Desktop: the main pointer is a mouse or trackpad. Same query as the
// .picker-field rules in style.css.
const typesDates = window.matchMedia("(pointer: fine)");
for (const inp of [spentDateInput, spentTimeInput]) {
  inp.addEventListener("input", updatePreview);
  // Tapping anywhere on the field opens the picker (where supported), on the
  // date currently entered. With a mouse the value is typed instead: no
  // picker on click, and not from the browser's shortcuts either (style.css
  // hides its icon).
  inp.addEventListener("click", () => {
    if (typesDates.matches) return;
    try { inp.showPicker(); } catch (_) {}
  });
  inp.addEventListener("keydown", (ev) => {
    const opensPicker = ev.key === " " || ev.key === "F4" || (ev.altKey && (ev.key === "ArrowDown" || ev.key === "ArrowUp"));
    if (typesDates.matches && opensPicker) ev.preventDefault();
  });
}
$select("#type").addEventListener("change", () => applyType());
// A transaction's currency must match its (source) balance: picking a
// balance fills in its currency (still selectable; the server reports a
// mismatch under the currency field).
function currencyFromBalance() {
  const b = allBalances.find((x) => x.uid === $select("#balance_uid").value);
  if (b) App.setCurrency($select("#currency"), b.currency);
  syncCurrency();
}
$select("#balance_uid").addEventListener("change", () => { currencyFromBalance(); fxAuto(); updateDirectionHint(); });
$select("#adjustment_direction").addEventListener("change", updateDirectionHint);
// Changing what the conversion depends on goes back to the market rate
// (like the API: a PUT without to_amount refetches).
function fxAuto() { fxManual = false; updateFx(); }
$select("#to_balance_uid").addEventListener("change", fxAuto);
$select("#currency").addEventListener("change", fxAuto);
$select("#currency").addEventListener("change", syncCurrency);
$button("#currency-change").addEventListener("click", openCurrency);
$button("#type-change").addEventListener("click", () => { showTypeField(true); $select("#type").focus(); });
// The currency code sits beside the amount, between it and the calculator
// button (calc.ts builds that row on DOMContentLoaded, before this runs).
document.addEventListener("DOMContentLoaded", () => {
  const unit = Object.assign(document.createElement("span"), { id: "currency-unit", className: "unit" });
  unit.setAttribute("aria-hidden", "true");
  $input("#amount").after(unit);
  $input("#amount").parentElement?.classList.add("with-unit");
});
for (const id of ["#interest_amount", "#fee_amount"]) {
  $(id).addEventListener("input", () => { fillCategories(currentType()); updateChargesTotal(); });
}
$input("#amount").addEventListener("input", updateChargesTotal);
$input("#amount").addEventListener("input", syncSale);
$input("#gain_loss").addEventListener("input", () => { saleFrom = "gain"; fillCategories(currentType()); syncSale(); });
$input("#sale_received").addEventListener("input", () => { saleFrom = "received"; syncSale(); });
$input("#entire_asset_sale").addEventListener("change", principalFromAsset);
$select("#to_balance_uid").addEventListener("change", principalFromAsset);
$input("#close_account").addEventListener("change", principalFromDebt);
$select("#to_balance_uid").addEventListener("change", principalFromDebt);
$select("#currency").addEventListener("change", updateChargesTotal);
$select("#currency").addEventListener("change", syncSale);
$input("#amount").addEventListener("input", () => { if (fxManual) { const p = fxPair(); if (p) showManualRate(p); } else updateFx(); });
// The market rate depends on the date only.
spentDateInput.addEventListener("change", () => { updatePreview(); if (!fxManual) updateFx(); });
spentTimeInput.addEventListener("change", updatePreview);
plannedBox.addEventListener("change", () => {
  plannedByHand = plannedBox.checked;
  showPlanned();
  // Recording a planned transfer looks its market rate up again: show it.
  if (!plannedByHand && editing?.status === "planned" && !fxManual) updateFx(true);
});
for (const id of ["#auto_post", "#manual_post"]) $input(id).addEventListener("change", showPlanned);
$input("#to_amount").addEventListener("input", () => { fxManual = true; fxGen++; const p = fxPair(); if (p) showManualRate(p); });
$button("#fx-reset").addEventListener("click", () => { fxAuto(); updateFx(true); });
// Picking a type replaces the picker in history, so Back (and Cancel /
// Save, which return to the list) skip it.
$("#tx-type-picker").addEventListener("click", (ev) => {
  if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  const a = (ev.target as Element).closest<HTMLAnchorElement>("a.type-choice");
  if (!a) return;
  ev.preventDefault();
  const u = new URL(a.href, location.href);
  App.navigate(u.pathname + u.search, { replace: true });
});
$button("#split-on").addEventListener("click", () => {
  setSplitting(true);
  const second = splitRows()[1];
  if (second) $input(".split-amount", second).focus();
});
$button("#split-off").addEventListener("click", () => { setSplitting(false); $select("#category_uid")._combo?.input.focus(); });
$button("#split-add").addEventListener("click", () => { $input(".split-amount", addSplitRow()).focus(); });
$select("#currency").addEventListener("change", updateSplitTotal);
$button("#now-btn").addEventListener("click", setNow);
$button("#cancel-btn").addEventListener("click", cancelForm);
$button("#delete-btn").addEventListener("click", deleteFromForm);
$button("#confirm-btn").addEventListener("click", confirmFromForm);
$form("#confirm-form").addEventListener("submit", submitConfirm);
$button("#confirm-cancel").addEventListener("click", closeConfirm);
confirmDate.addEventListener("input", showConfirmTime);
confirmDialog.addEventListener("cancel", (ev) => { if (confirmBusy) ev.preventDefault(); });
confirmDialog.addEventListener("close", () => { confirming = null; });
window.addEventListener("popstate", closeConfirm); // it belongs to the page left
form.addEventListener("submit", submitTransaction);
// Filters apply as soon as they change; there is no Filter button (issue
// #283). Search waits for a pause in typing; Enter applies it at once.
// loadTransactions drops responses overtaken by a later change.
let searchTimer: number | undefined;
function applyNow() { clearTimeout(searchTimer); applyFilters(); }
$form("#filter-form").addEventListener("submit", (ev) => { ev.preventDefault(); applyNow(); });
$input("#filter-q").addEventListener("input", () => { updateViewLinks(); clearTimeout(searchTimer); searchTimer = setTimeout(applyFilters, 300); });
$input("#filter-q").addEventListener("keydown", (ev) => { if (ev.key === "Enter") { ev.preventDefault(); applyNow(); } });
for (const id of ["#filter-from", "#filter-to", "#filter-type"]) $(id).addEventListener("change", applyNow);
$button("#filter-clear").addEventListener("click", () => {
  $input("#filter-from").value = "";
  $input("#filter-to").value = "";
  $select("#filter-type").value = "";
  $input("#filter-q").value = "";
  applyNow();
});
// Under an empty list: drops the dates and keeps the type. The button goes
// away, so the focus moves to the text above it.
allDatesBtn.addEventListener("click", () => {
  $input("#filter-from").value = "";
  $input("#filter-to").value = "";
  applyNow();
  listStatus.focus();
});

const list = { view: "#view-transactions", section: "transactions", title: "", enter: enterList };
App.route("/transactions", list);
const formRoute = { view: "#view-transaction-form", section: "transactions", enter: enterForm, onEscape: cancelForm };
App.route("/transactions/new", { ...formRoute, title: "Add transaction" }); // type picker, or the form with ?type=
App.route("/transactions/:uid/edit", { ...formRoute, title: "Edit transaction" });
