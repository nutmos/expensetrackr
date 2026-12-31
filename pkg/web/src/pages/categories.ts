// Categories: list page (/categories) and add/edit page (/categories/new,
// /categories/<uid>/edit).
import type { Category, CategoryList, CategoryType, Reply } from "../api";
import { currencyText, fillCurrencySelect, loadCurrencies, setCurrency } from "../lib/currencies";
import { $, $button, $form, $input, $select, button, cell, el, fillTable, link, scrollable } from "../lib/dom";
import type { Column } from "../lib/dom";
import { setFlash, showFlash, takeFlash } from "../lib/flash";
import { countOf, fmtAmount } from "../lib/format";
import { clearErrors, showFieldErrors, statusLine, submitting } from "../lib/forms";
import { errText, getJSON, networkError, requestTracker, send, sendJSON } from "../lib/request";
import { returnToList, route } from "../lib/router";
import type { RouteParams } from "../lib/router";
import { addCombobox } from "../widgets/combobox";
import { actionsCell } from "../widgets/row-menu";

/** Body of POST /api/categories and PUT /api/categories/:uid. */
interface CategoryPayload {
  name: string;
  type: CategoryType;
  description: string;
  budget?: string;
  budget_currency?: string;
}

const form = $form("#category-form");
const nameInput = $input("#c-name");
const typeSelect = $select("#c-type");
const budgetInput = $input("#c-budget");
const budgetCurrencySelect = $select("#c-budget-currency");
const submitBtn = $button("#c-submit-btn");
const formTitle = $("#c-form-title");
const listStatus = $("#c-list-status");
const groupsEl = $("#c-groups");
const LIST = "/categories";

let editing: Category | null = null; // category being edited (edit page), or null
const visits = requestTracker();
const setStatus = statusLine($("#c-form-status"));

// Budgets are for expense categories only (issue #250).
function syncBudgetField() {
  $("#c-budget-field").hidden = typeSelect.value !== "expense";
}

// The currency a new budget starts in: the one the user spends in most,
// else their base currency (default_budget_currency, issue #277).
async function defaultBudgetCurrency() {
  try {
    const { res, body } = await getJSON<CategoryList>("/api/categories?type=expense");
    return (res.ok && body.default_budget_currency) || "";
  } catch (_) { return ""; }
}

// ---- Form page: /categories/new and /categories/<uid>/edit -----------------

function resetForm(isEdit: boolean) {
  editing = null;
  form.reset();
  clearErrors(form);
  setStatus("");
  form.hidden = isEdit; // until loaded
  // The type is fixed once the category exists (issue #185).
  typeSelect.disabled = isEdit;
  $("#c-type-hint").hidden = !isEdit;
  formTitle.textContent = isEdit ? "Edit category" : "Add a category";
  submitBtn.textContent = isEdit ? "Save changes" : "Save category";
}

async function enterForm({ uid }: RouteParams, query: URLSearchParams) {
  const isCurrent = visits.begin();
  resetForm(uid !== undefined);
  if (uid) return openCategory(uid, isCurrent);
  if (query.get("type") === "income") typeSelect.value = "income";
  syncBudgetField();
  nameInput.focus();
  const [currency] = await Promise.all([defaultBudgetCurrency(), fillCurrencySelect(budgetCurrencySelect, { mine: true })]);
  if (isCurrent() && currency && !budgetCurrencySelect.value) setCurrency(budgetCurrencySelect, currency);
}

async function openCategory(uid: string, isCurrent: () => boolean) {
  try {
    const [{ res, body }, currency] = await Promise.all([
      getJSON<Category>(`/api/categories/${uid}`), defaultBudgetCurrency(), fillCurrencySelect(budgetCurrencySelect, { mine: true }),
    ]);
    if (!isCurrent()) return;
    if (!res.ok) {
      setStatus(res.status === 404 ? "This category does not exist (it may have been deleted)." : body.error || `Could not load category (${res.status})`, "bad");
      return;
    }
    editing = body;
    showCategory(body, currency);
  } catch (err) {
    if (isCurrent()) setStatus(networkError(err), "bad");
  }
}

function showCategory(category: Category, budgetCurrency: string) {
  form.hidden = false;
  formTitle.textContent = `Edit category “${category.name}”`;
  nameInput.value = category.name;
  typeSelect.value = category.type;
  $input("#c-description").value = category.description || "";
  budgetInput.value = category.budget || "";
  setCurrency(budgetCurrencySelect, category.budget_currency || budgetCurrency);
  syncBudgetField();
  nameInput.focus();
}

function formPayload(): CategoryPayload {
  const type = editing ? editing.type : typeSelect.value as CategoryType; // the type cannot change
  const budget = budgetInput.value.trim();
  return {
    name: nameInput.value.trim(),
    type,
    description: $input("#c-description").value.trim(),
    ...(type === "expense" && budget ? { budget, budget_currency: budgetCurrencySelect.value } : {}),
  };
}

async function save() {
  const isEdit = editing !== null;
  const { res, body } = await sendJSON<Reply<Category>>(isEdit ? "PUT" : "POST", editing ? `/api/categories/${editing.uid}` : "/api/categories", formPayload());
  if (!res.ok) {
    showFieldErrors(form, body.fields);
    setStatus(isEdit && res.status === 404 ? "This category no longer exists (it may have been deleted)."
      : body.error || `Request failed (${res.status})`, "bad");
    return;
  }
  setFlash("categories", `${isEdit ? "Updated" : "Saved"} “${body.name}”.`, body.uid);
  editing = null;
  returnToList(LIST);
}

const cancelForm = () => returnToList(LIST);

// ---- List page: /categories -------------------------------------------------

async function remove(category: Category) {
  if (!confirm(`Delete ${category.type} category “${category.name}”?`)) return;
  const { res, body } = await send("DELETE", `/api/categories/${category.uid}`);
  if (!res.ok && res.status !== 404) {
    // e.g. 409: still used by transactions.
    showFlash("categories", body.error || `Delete failed (${res.status})`, { bad: true });
    return;
  }
  showFlash("categories", `Deleted “${category.name}”.`);
  await loadCategories();
}

const GROUPS: { type: CategoryType; label: string; columns: Column[] }[] = [
  { type: "expense", label: "Expense categories", columns: [["Name"], ["Description"], ["Monthly budget", "num"], [""]] },
  { type: "income", label: "Income categories", columns: [["Name"], ["Description"], [""]] },
];

const budgetCell = ({ budget, budget_currency }: Category) => (budget
  ? cell(`${fmtAmount(budget)} ${currencyText(budget_currency ?? "")}`, "num budget")
  : cell("—", "num muted budget"));

function categoryRow(category: Category, highlightUID?: string | null) {
  const row = el("tr", category.uid === highlightUID ? "just-saved" : "");
  row.dataset.uid = category.uid;
  row.append(
    cell(category.name),
    cell(category.description || "", "note"),
    ...(category.type === "expense" ? [budgetCell(category)] : []),
    actionsCell(
      link("Edit", `/categories/${encodeURIComponent(category.uid)}/edit`, "button edit"),
      button("Delete", "danger", () => remove(category)),
    ),
  );
  return row;
}

function render(categories: Category[], highlightUID?: string | null) {
  groupsEl.replaceChildren();
  for (const { type, label, columns } of GROUPS) {
    const members = categories.filter((category) => category.type === type);
    groupsEl.append(el("h3", "", `${label} (${members.length})`));
    if (!members.length) {
      groupsEl.append(el("p", "group-empty", "None yet."));
      continue;
    }
    const table = el("table", "category-table");
    table.dataset.type = type;
    fillTable(table, columns, members.map((category) => categoryRow(category, highlightUID)));
    groupsEl.append(scrollable(table));
  }
}

async function loadCategories(highlightUID?: string | null) {
  const isCurrent = visits.begin();
  listStatus.textContent = "Loading…";
  try {
    const { res, body } = await getJSON<CategoryList>("/api/categories");
    if (!isCurrent()) return;
    if (!res.ok) {
      listStatus.textContent = body.error || `Failed (${res.status})`;
      return;
    }
    await loadCurrencies(); // flags for budget currencies
    if (!isCurrent()) return;
    render(body.categories, highlightUID);
    listStatus.textContent = body.count === 0 ? "No categories yet." : `${countOf(body.count, "category", "categories")}.`;
  } catch (err) {
    if (isCurrent()) listStatus.textContent = "Failed to load categories: " + errText(err);
  }
}

// ---- Init ----------------------------------------------------------------

form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  clearErrors(form);
  setStatus("");
  submitting(submitBtn, setStatus, save);
});
typeSelect.addEventListener("change", syncBudgetField);
addCombobox(budgetCurrencySelect);
$button("#c-cancel-btn").addEventListener("click", cancelForm);

route("/categories", { view: "#view-categories", section: "categories", title: "Categories", enter: () => loadCategories(takeFlash("categories")) });
const formRoute = { view: "#view-category-form", section: "categories", enter: enterForm, onEscape: cancelForm };
route("/categories/new", { ...formRoute, title: "Add category" });
route("/categories/:uid/edit", { ...formRoute, title: "Edit category" });
