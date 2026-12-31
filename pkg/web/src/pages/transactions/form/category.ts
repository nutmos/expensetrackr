// The transaction's category: one field, or for an expense or income split
// into parts (issue #237), each with its own amount, category and note. While
// split, the single field is hidden and the amount is the total of the parts
// (read-only; the server computes it, so it is not sent).
import type { CategoryType } from "../../../api";
import { isNegative, isPlainDecimal, isZero } from "../../../lib/decimal";
import { $, $button, $input, $select, button, el, fireInput, option, selectIfOffered } from "../../../lib/dom";
import { addCalculator, setCalculatorHidden } from "../../../widgets/calculator";
import { addCombobox, focusCombobox } from "../../../widgets/combobox";
import { categories } from "../data";
import { TYPES } from "../types";
import type { SplitPayload } from "../types";
import { amountInput, categorySelect, currentType, feeInput, gainLossInput, interestInput, sumInCurrency, typedAmount } from "./fields";

const isLoss = () => isNegative(gainLossInput.value.trim());

// The kind of category the form needs now. A debt repayment may have an
// expense category for its interest and fees only, and an asset sale one for
// its gain (income) or loss (expense) only.
function categoryKind(): CategoryType | undefined {
  switch (currentType()) {
    case "repay_debt": return "expense";
    case "asset_sale": return isLoss() ? "expense" : "income";
    default: return TYPES[currentType()].category;
  }
}

/** Whether the category field applies to the form as it is now. */
export function needsCategory(): boolean {
  switch (currentType()) {
    case "repay_debt": return !isZero(interestInput.value) || !isZero(feeInput.value);
    case "asset_sale": return !isZero(gainLossInput.value);
    default: return !!TYPES[currentType()].category;
  }
}

function categoryLabel() {
  switch (currentType()) {
    case "repay_debt": return "Category of interest & fees (optional)";
    case "asset_sale": return `Category of the ${isLoss() ? "loss" : "gain"} (optional)`;
    default: return "Category";
  }
}

// Offers the categories of the kind needed and selects keep if it is one of
// them; returns how many there are.
function fillOptions(select: HTMLSelectElement, placeholder: string, keep: string) {
  const kind = categoryKind();
  const offered = categories.filter((category) => category.type === kind);
  select.replaceChildren(option("", placeholder), ...offered.map(({ uid, name }) => option(uid, name)));
  selectIfOffered(select, keep);
  return offered.length;
}

/**
 * Shows and fills the category field, or those of the splits, for the current
 * type; the server reports a missing one under category_uid.
 */
export function fillCategory(keep = categorySelect.value): void {
  $("#category-field").hidden = !needsCategory() || splitting;
  $button("#split-on").hidden = !TYPES[currentType()].canSplit;
  for (const { category } of splitRows()) fillSplitCategory(category);
  $("#category-label").textContent = categoryLabel();
  const count = fillOptions(categorySelect, "Select a category…", keep);
  $("#category-hint").textContent = count || !needsCategory() ? "" : `No ${categoryKind()} categories yet; add one first.`;
}

// ---- Splits ----------------------------------------------------------------

const MAX_SPLITS = 50;
// The parts of a split, by the API's names, and what they are called.
const SPLIT_FIELDS = [["amount", "amount"], ["category_uid", "category"], ["note", "note"]] as const;

const splitsList = $("#splits-list");
const addSplitBtn = $button("#split-add");
let splitting = false;
export const isSplit = (): boolean => splitting;

const splitRows = () => [...splitsList.querySelectorAll<HTMLElement>(".split-row")].map((row) => ({
  row,
  amount: $input(".split-amount", row),
  category: $select(".split-category", row),
  note: $input(".split-note", row),
}));

const fillSplitCategory = (select: HTMLSelectElement, keep = select.value) => fillOptions(select, "Category…", keep);

// Field names follow the API's error keys (splits[i].amount, ...), so
// showFieldErrors puts each message under its row.
function numberSplits() {
  const rows = splitRows();
  rows.forEach(({ row }, i) => {
    for (const [field, label] of SPLIT_FIELDS) {
      const name = `splits[${i}].${field}`;
      const input = $input(`[data-split="${field}"]`, row); // category_uid: a select
      input.name = name;
      input.setAttribute("aria-label", `Split ${i + 1} ${label}`);
      $(`.err[data-split="${field}"]`, row).dataset.for = name;
    }
    const removeBtn = $button(".split-remove", row);
    removeBtn.setAttribute("aria-label", `Remove split ${i + 1}`);
    removeBtn.disabled = rows.length <= 2;
  });
  addSplitBtn.disabled = rows.length >= MAX_SPLITS;
}

function textInput(field: string, className: string, placeholder: string, value = "") {
  const input = el("input", className);
  input.type = "text";
  input.placeholder = placeholder;
  input.value = value;
  input.dataset.split = field;
  return input;
}

function addSplit(split: Partial<SplitPayload> = {}) {
  const amount = textInput("amount", "split-amount", "Amount", split.amount);
  amount.inputMode = "decimal";
  amount.autocomplete = "off";
  amount.dataset.calc = "";
  const category = el("select", "split-category");
  category.dataset.split = "category_uid";
  const note = textInput("note", "split-note", "Note (optional)", split.note);
  note.maxLength = 200;
  const row = el("div", "split-row");
  const removeBtn = button("×", "secondary split-remove", () => {
    row.remove();
    numberSplits();
    updateSplitTotal();
  });
  const errors = el("div", "split-errs");
  for (const [field] of SPLIT_FIELDS) {
    const errorEl = el("small", "err");
    errorEl.dataset.split = field;
    errors.append(errorEl);
  }
  row.append(amount, category, note, removeBtn, errors);
  splitsList.append(row);
  fillSplitCategory(category, split.category_uid || "");
  addCombobox(category);
  addCalculator(amount);
  amount.addEventListener("input", updateSplitTotal);
  numberSplits();
  return amount;
}

/** The amount field shows the total of the split amounts. */
export function updateSplitTotal(): void {
  if (!splitting) return;
  const amounts = splitRows().map(({ amount }) => typedAmount(amount)).filter(Boolean);
  if (!amounts.every(isPlainDecimal)) return; // an expression or a typo: keep the last total
  const total = amounts.length ? sumInCurrency(amounts) : "";
  if (amountInput.value === total) return;
  amountInput.value = total;
  fireInput(amountInput);
}

/** Splits the transaction: into splits, or the current amount and category plus an empty part. */
export function startSplitting(splits?: SplitPayload[]): void {
  if (splitting) return;
  const parts = splits ?? [{ amount: amountInput.value.trim(), category_uid: categorySelect.value }, {}];
  splitsList.replaceChildren();
  splitting = true;
  parts.forEach(addSplit);
  showSplitting();
}

/** Back to one category: the first split's. The total stays as the amount. */
export function stopSplitting(): void {
  const [first] = splitRows();
  splitting = false;
  splitsList.replaceChildren();
  if (first?.category.value) categorySelect.value = first.category.value;
  showSplitting();
}

function showSplitting() {
  $("#splits-field").hidden = !splitting;
  amountInput.readOnly = splitting;
  setCalculatorHidden(amountInput, splitting);
  showAmountLabel();
  fillCategory();
  updateSplitTotal();
}

export function showAmountLabel(): void {
  const isPrincipal = currentType() === "repay_debt" || currentType() === "asset_sale";
  $("#amount-label").textContent = isPrincipal ? "Principal" : splitting ? "Amount (total of the splits)" : "Amount";
}

/** The splits as the API takes them. */
export const splitPayload = (): SplitPayload[] => splitRows().map(({ amount, category, note }) => {
  const noteText = note.value.trim();
  return { amount: amount.value.trim(), category_uid: category.value, ...(noteText ? { note: noteText } : {}) };
});

// ---- Init ------------------------------------------------------------------

addCombobox(categorySelect);
$button("#split-on").addEventListener("click", () => {
  startSplitting();
  splitRows()[1]?.amount.focus();
});
$button("#split-off").addEventListener("click", () => {
  stopSplitting();
  focusCombobox(categorySelect);
});
addSplitBtn.addEventListener("click", () => addSplit().focus());
