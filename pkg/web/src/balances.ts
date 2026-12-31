// Balances: list page (/balances), a balance's transactions (/balances/<uid>,
// issue #175) and add/edit page (/balances/new, /balances/<uid>/edit).
// All user data is rendered with textContent / input .value (never innerHTML).
import type {
  Balance, BalanceDeleted, BalanceKind, BalanceList, BalanceTotals, BalanceTransactionsReport, BalanceType, Me,
  ReportBalanceEntry, ReportBalanceRef, Reply, TransactionType, VersionedReply,
} from "./api";
import { Combobox } from "./combobox";
import { $, $button, $form, $input, $link, $select, $table, errText } from "./dom";
import { App } from "./router";
import type { RouteParams, ShareInfo, StatusKind } from "./router";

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

const { cell, button, link } = App;
const form = $form("#balance-form");
const typeSel = $select("#b-type");
const statusEl = $("#b-form-status");
const listStatus = $("#b-list-status");
const groupsEl = $("#b-groups");
const totalsBody = $("#b-totals tbody");
const LIST = "/balances";

const TYPES: { id: BalanceType; label: string; kind: BalanceKind }[] = [
  { id: "payment_account", label: "Payment accounts", kind: "asset" },
  { id: "credit_card", label: "Credit cards", kind: "liability" },
  { id: "other_asset", label: "Other assets", kind: "asset" },
  { id: "other_liability", label: "Other liabilities", kind: "liability" },
];
const kindOf = (type: string | undefined) => TYPES.find((t) => t.id === type)?.kind;

let editing: Balance | null = null; // balance being edited (edit page), or null
let gen = 0; // ignore responses for pages we already left

const setStatus = (text: string, kind?: StatusKind) => App.setStatus(statusEl, text, kind);
const conflictBox = $("#b-conflict");
const amountText = (b: Partial<Balance>) => (kindOf(b.type) === "asset" ? `balance ${b.balance}` : `debt ${b.debt}, limit ${b.limit}`) + ` ${b.currency}`;

// ---- Form page: /balances/new and /balances/<uid>/edit ----------------------

// Show the amount fields for the selected type; hidden fields are not sent.
function syncTypeFields() {
  const kind = kindOf(typeSel.value);
  form.querySelectorAll<HTMLElement>(".asset-only").forEach((el) => (el.hidden = kind !== "asset"));
  form.querySelectorAll<HTMLElement>(".liability-only").forEach((el) => (el.hidden = kind !== "liability"));
}

function resetForm() {
  form.reset();
  typeSel.value = "payment_account";
  typeSel.disabled = false;
  $("#b-type-note").hidden = true;
  $("#b-edit-hint").hidden = true;
  $("#b-currency-hint").hidden = true;
  $("#b-new-hint").hidden = false;
  $button("#b-delete-btn").hidden = true; // shown once an existing balance loads
  App.hideConflict(conflictBox);
  syncTypeFields();
  App.clearErrors(form);
  setStatus("");
}

// Default currency for a new balance: the signed-in user's base currency
// from Settings (preferences.base_currency in GET /api/auth/me). Read on
// every visit, so a change in Settings applies at once. "" leaves the
// picker empty: so it is for the first balance of a user who has not
// chosen a base currency, since that balance's currency becomes it (issue
// #277), rather than a default the user did not pick.
async function defaultCurrency(): Promise<{ cur: string; first?: boolean }> {
  try {
    const [meRes, listRes] = await Promise.all([fetch("/api/auth/me"), fetch("/api/balances?include_hidden=1")]);
    if (!meRes.ok || !listRes.ok) return { cur: "" };
    const [me, list]: [Me, BalanceList] = await Promise.all([meRes.json(), listRes.json()]);
    const cur = (me.preferences && me.preferences.base_currency) || "";
    if (!list.count && !me.base_currency_chosen) return { cur: "", first: true };
    return { cur };
  } catch (_) { return { cur: "" }; }
}

async function enterForm(params: RouteParams) {
  const my = ++gen;
  editing = null;
  resetForm();
  form.hidden = false;
  if (!params.uid) {
    $("#b-form-title").textContent = "Add a balance";
    $button("#b-submit-btn").textContent = "Save balance";
    await Promise.all([App.fillCurrencySelect($select("#b-currency"), { mine: true }), defaultCurrency()]).then(([, { cur, first }]) => {
      if (my !== gen) return;
      $("#b-currency-hint").hidden = !first;
      if (cur && !$select("#b-currency").value) App.setCurrency($select("#b-currency"), cur);
    });
    if (my !== gen) return;
    $input("#b-name").focus();
    return;
  }
  $("#b-form-title").textContent = "Edit balance";
  $button("#b-submit-btn").textContent = "Save changes";
  form.hidden = true; // until loaded
  try {
    const [res] = await Promise.all([fetch(`/api/balances/${params.uid}`), App.fillCurrencySelect($select("#b-currency"), { mine: true })]);
    const b: Reply<Balance> = await res.json().catch(() => ({}));
    if (my !== gen) return;
    if (!res.ok) {
      setStatus(res.status === 404 ? "This balance does not exist (it may have been deleted)." : b.error || `Could not load balance (${res.status})`, "bad");
      return;
    }
    editing = b;
  } catch (err) {
    if (my === gen) setStatus("Network error: " + errText(err), "bad");
    return;
  }
  const b = editing;
  form.hidden = false;
  $("#b-form-title").textContent = `Edit balance “${b.name}”`;
  $input("#b-name").value = b.name;
  typeSel.value = b.type;
  typeSel.disabled = true; // type is immutable once created
  $("#b-type-note").hidden = false;
  App.setCurrency($select("#b-currency"), b.currency);
  $input("#b-description").value = b.description || "";
  $input("#b-balance").value = b.balance ?? "";
  $input("#b-debt").value = b.debt ?? "";
  $input("#b-limit").value = b.limit ?? "";
  $("#b-edit-hint").hidden = false;
  $("#b-new-hint").hidden = true;
  $button("#b-delete-btn").hidden = false; // Delete lives here, not on the list (issue #226)
  syncTypeFields();
  $input("#b-name").focus();
}

function payload() {
  const p: BalancePayload = {
    name: $input("#b-name").value.trim(),
    // The type is fixed after creation; an edit always sends the stored one.
    type: editing ? editing.type : typeSel.value as BalanceType,
    currency: $select("#b-currency").value.toUpperCase(),
    description: $input("#b-description").value.trim(),
  };
  if (kindOf(p.type) === "asset") {
    p.balance = $input("#b-balance").value.trim();
  } else {
    p.debt = $input("#b-debt").value.trim();
    p.limit = $input("#b-limit").value.trim();
  }
  return p;
}

async function submit(ev: SubmitEvent) {
  ev.preventDefault();
  App.clearErrors(form);
  App.hideConflict(conflictBox);
  setStatus("");
  const isEdit = editing !== null;
  const btn = $button("#b-submit-btn");
  btn.disabled = true;
  try {
    // Edits send the version they were based on (If-Match); a change made
    // meanwhile (a transaction, another tab) is answered with 409.
    const res = await fetch(editing ? `/api/balances/${editing.uid}` : "/api/balances", {
      method: isEdit ? "PUT" : "POST",
      headers: { "Content-Type": "application/json", ...(editing ? App.ifMatch(editing.version) : {}) },
      body: JSON.stringify(payload()),
    });
    const body: VersionedReply<Balance> = await res.json().catch(() => ({}));
    if (editing && res.status === 409 && body.code === "version_conflict") {
      const cur = body.current || {};
      const uid = editing.uid;
      App.showConflict(conflictBox,
        `“${cur.name || editing.name}” was changed after you opened this page (for example by a transaction or in another tab), so your changes were not saved. ` +
        `It now has ${amountText(cur)}. Reload to see the latest values, then make your change again.`,
        () => enterForm({ uid }));
      setStatus("Not saved: changed elsewhere.", "bad");
      return;
    }
    if (!res.ok) {
      App.showFieldErrors(form, body.fields);
      let msg = body.error || `Request failed (${res.status})`;
      if (isEdit && res.status === 404) msg = "This balance no longer exists (it may have been deleted).";
      setStatus(msg, "bad");
      return;
    }
    App.setFlash("balances", `${isEdit ? "Updated" : "Saved"} “${body.name}”.`, body.uid);
    editing = null;
    App.returnToList(LIST, App.BALANCE_PAGE_RE);
  } catch (err) {
    setStatus("Network error: " + errText(err), "bad");
  } finally {
    btn.disabled = false;
  }
}

function cancelForm() { App.returnToList(LIST, App.BALANCE_PAGE_RE); }

// ---- Delete (edit page only, issue #226) ------------------------------------

const deleteDialog = $<HTMLDialogElement>("#b-delete-dialog");

// Asks how to remove b: resolves "hide", "delete" or "cancel".
function askDelete(b: Balance): Promise<string> {
  $("#b-delete-title").textContent = `Delete “${b.name}”?`;
  $("#b-delete-msg").textContent =
    "Deleting the balance also deletes its transactions and undoes their effect on your other balances. This cannot be undone.";
  $button("#b-delete-confirm").textContent = "Delete balance";
  // Hiding is the alternative that keeps the transactions.
  $button("#b-delete-hide").hidden = b.hidden;
  $("#b-delete-hide-note").hidden = b.hidden;
  return new Promise((resolve) => {
    deleteDialog.returnValue = "cancel";
    deleteDialog.addEventListener("close", () => resolve(deleteDialog.returnValue || "cancel"), { once: true });
    deleteDialog.showModal();
  });
}

// Delete (or hide) the balance being edited. A change made after the page
// was opened (409) shows the conflict box and nothing is changed.
async function deleteFromForm() {
  const b = editing;
  if (!b) return;
  const btn = $button("#b-delete-btn");
  btn.disabled = true;
  App.hideConflict(conflictBox);
  setStatus("");
  try {
    const choice = await askDelete(b);
    if (editing !== b || (choice !== "hide" && choice !== "delete")) return;
    const hide = choice === "hide";
    const res = await fetch(hide ? `/api/balances/${b.uid}/hide` : `/api/balances/${b.uid}`,
      { method: hide ? "POST" : "DELETE", headers: App.ifMatch(b.version) });
    const body: Reply<BalanceDeleted> = await res.json().catch(() => ({}));
    if (res.status === 409) {
      App.showConflict(conflictBox,
        `“${b.name}” was changed after you opened this page (for example by a transaction or in another tab), so it was not ${hide ? "hidden" : "deleted"}. ` +
        `Reload to see the latest values, then try again if you still want to.`,
        () => enterForm({ uid: b.uid }));
      setStatus(`Not ${hide ? "hidden" : "deleted"}: changed elsewhere.`, "bad");
      return;
    }
    if (!res.ok && res.status !== 404) {
      setStatus(body.error || `${hide ? "Hide" : "Delete"} failed (${res.status})`, "bad");
      return;
    }
    editing = null;
    if (hide) {
      App.setFlash("balances", `Hid “${b.name}”. Its transactions are kept; tick “Show hidden” to see it again.`, b.uid);
      App.returnToList(LIST, App.BALANCE_PAGE_RE);
      return;
    }
    const n = body.deleted_transactions || 0;
    App.setFlash("balances", `Deleted “${b.name}”` + (n ? ` and ${n} transaction${n === 1 ? "" : "s"}.` : "."));
    // Not back to the balance's own transactions page: it is gone.
    App.returnToList(LIST);
  } catch (err) {
    setStatus("Network error: " + errText(err), "bad");
  } finally {
    btn.disabled = false;
  }
}

// ---- List page: /balances ---------------------------------------------------

const showHidden = $input("#b-show-hidden");

// A 409 on a list action: the balance changed after the list was loaded.
function staleAlert(b: Balance, what: string) {
  alert(`“${b.name}” changed after this list was loaded (for example by a transaction), so it was not ${what}. The list has been refreshed; check it and try again if you still want to.`);
}

// Hide (or show again) a balance; its transactions are kept.
async function setHidden(b: Balance, hidden: boolean) {
  const res = await fetch(`/api/balances/${b.uid}/${hidden ? "hide" : "unhide"}`, { method: "POST", headers: App.ifMatch(b.version) });
  if (res.status === 409) staleAlert(b, hidden ? "hidden" : "shown");
  else if (!res.ok && res.status !== 404) alert(`${hidden ? "Hide" : "Show"} failed (${res.status})`);
  else if (res.ok) {
    App.setFlash("balances", hidden
      ? `Hid “${b.name}”. Its transactions are kept${showHidden.checked ? "" : "; tick “Show hidden” to see it again"}.`
      : `“${b.name}” is shown again.`, b.uid);
  }
  $("#flash-balances").hidden = true;
  await loadBalances(App.takeFlash("balances"));
}

// An amount cell (issue #188): negatives in brackets, never red; a
// liability's debt (debt = true) in the debt colour, owed amounts positive.
function moneyCell(value: string | null, debt?: boolean) {
  return cell(App.fmtBalance(value ?? ""), debt ? "num debt-text" : "num");
}

// One table per balance type (issue #285): empty groups are left out (the
// "+ Add balance" link at the top adds any type), a description sits under
// the name instead of in a column of its own, and a row's actions are one
// menu right after its amounts (as on transaction lists, issue #276).
function renderGroups(items: Balance[], highlightUID?: string | null) {
  groupsEl.replaceChildren();
  if (items.length) {
    const hint = document.createElement("p");
    hint.className = "muted small";
    hint.textContent = "Select a name to see that balance's transactions.";
    groupsEl.append(hint);
  }
  for (const t of TYPES) {
    const rows = items.filter((b) => b.type === t.id);
    if (rows.length === 0) continue;
    const h = document.createElement("h3");
    h.textContent = `${t.label} (${rows.length})`;
    groupsEl.append(h);
    const table = document.createElement("table");
    table.className = "balance-table";
    table.dataset.type = t.id;
    const head = t.kind === "asset"
      ? ["Name", "Currency", "Balance", ""]
      : ["Name", "Currency", "Debt", "Limit", "Available", ""];
    const thead = document.createElement("thead");
    const htr = document.createElement("tr");
    head.forEach((label, i) => {
      const th = document.createElement("th");
      th.textContent = label;
      if (["Balance", "Debt", "Limit", "Available"].includes(label)) th.className = "num";
      if (label === "Name") th.className = "col-name";
      if (label === "Currency") th.className = "col-cur";
      if (i === head.length - 1) { th.className = "col-actions"; th.setAttribute("aria-label", "Actions"); }
      htr.append(th);
    });
    thead.append(htr);
    const tbody = document.createElement("tbody");
    for (const b of rows) {
      const tr = document.createElement("tr");
      tr.dataset.uid = String(b.uid);
      if (highlightUID && b.uid === highlightUID) tr.classList.add("just-saved");
      if (b.hidden) tr.classList.add("is-hidden");
      // The name opens the balance's transactions (issue #175).
      const nameTd = document.createElement("td");
      const nameLink = link(b.name, `/balances/${encodeURIComponent(b.uid)}`, "balance-link");
      nameLink.title = `Show the transactions of “${b.name}”`;
      nameTd.append(nameLink);
      if (b.hidden) {
        const badge = document.createElement("span");
        badge.className = "badge hidden-badge";
        badge.textContent = "hidden";
        badge.title = "Hidden: kept with its transactions, but left out of the list and the transaction form";
        nameTd.append(badge);
      }
      if (b.over_limit) {
        const badge = document.createElement("span");
        badge.className = "badge over";
        badge.textContent = "over limit";
        badge.title = "Debt is higher than the limit";
        nameTd.append(badge);
      }
      if (b.description) {
        const desc = document.createElement("span");
        desc.className = "muted balance-desc";
        desc.textContent = b.description;
        nameTd.append(desc);
      }
      tr.append(nameTd, cell(App.currencyText(b.currency)));
      if (t.kind === "asset") {
        tr.append(moneyCell(b.balance));
      } else {
        tr.append(moneyCell(b.debt, true), moneyCell(b.limit), moneyCell(b.available));
      }
      const actions = document.createElement("td");
      actions.className = "actions-cell";
      actions.append(
        // Delete (and Hide, offered from its dialog) is on the edit page
        // (issue #226); only a hidden balance (listed with "Show hidden")
        // gets a button here, to show it again.
        ...(b.hidden ? [button("Show", "edit", () => setHidden(b, false))] : []),
        App.rowMenu({
          editHref: `/balances/${encodeURIComponent(b.uid)}/edit`,
          shareInfo: () => balanceShareInfo(b, b.kind === "liability" ? b.debt : b.balance),
          label: `Actions for ${b.name}`,
        }),
      );
      tr.append(actions);
      // Column names for the narrow-screen card layout (style.css).
      [...tr.cells].forEach((td, i) => { if (head[i]) td.dataset.label = head[i]; });
      tbody.append(tr);
    }
    table.append(thead, tbody);
    const wrap = document.createElement("div");
    wrap.className = "table-wrap";
    wrap.append(table);
    groupsEl.append(wrap);
  }
}

function renderTotals(totals: BalanceTotals[]) {
  totalsBody.replaceChildren();
  if (!totals.length) {
    const tr = document.createElement("tr");
    const td = cell("No balances yet.", "muted");
    td.colSpan = 6;
    tr.append(td);
    totalsBody.append(tr);
    return;
  }
  for (const t of totals) {
    const tr = document.createElement("tr");
    tr.append(cell(App.currencyText(t.currency)), moneyCell(t.assets), moneyCell(t.liabilities, true), moneyCell(t.net),
      moneyCell(t.credit_limit), moneyCell(t.available_credit));
    totalsBody.append(tr);
  }
  App.labelCells($table("#b-totals"));
}

async function loadBalances(highlightUID?: string | null) {
  const my = ++gen;
  listStatus.textContent = "Loading…";
  try {
    // Currencies (cached) first, so the list can show flags.
    const url = "/api/balances" + (showHidden.checked ? "?include_hidden=true" : "");
    const [res] = await Promise.all([fetch(url), App.loadCurrencies()]);
    const body: Reply<BalanceList> = await res.json();
    if (my !== gen) return;
    if (!res.ok) {
      listStatus.textContent = body.error || `Failed (${res.status})`;
      return;
    }
    renderGroups(body.balances, highlightUID);
    renderTotals(body.totals);
    const hiddenN = body.balances.filter((b) => b.hidden).length;
    listStatus.textContent = body.count === 0
      // With empty groups left out (issue #285), this line is the page's
      // empty state: say how to add one.
      ? (showHidden.checked
        ? "No balances yet. Add one with “+ Add balance”."
        : "No balances to show. Add one with “+ Add balance” (hidden balances are listed with “Show hidden”).")
      : `${body.count} balance${body.count === 1 ? "" : "s"}` + (hiddenN ? `, ${hiddenN} hidden.` : ".");
  } catch (err) {
    if (my === gen) listStatus.textContent = "Failed to load balances: " + errText(err);
  }
}

// ---- Transactions page: /balances/<uid> (issue #175) ------------------------
// Every transaction that moved the balance (GET /api/reports/balance-
// transactions), newest first, with money in / out and the amount after
// each one. The only filter is a date range, kept in the URL
// (?from=YYYY-MM-DD&to=YYYY-MM-DD); without one it defaults to the shared
// remembered range or the current month (App.dateFilter).

const bdBody = $("#bd-body");
const bdStatus = $("#bd-status");
const TYPE_NAME: Record<BalanceType, string> = { payment_account: "Payment account", credit_card: "Credit card", other_asset: "Other asset", other_liability: "Other liability" };
const TX_TYPE_LABEL: Record<TransactionType, string> = {
  expense: "Expense", income: "Income", transfer: "Transfer", asset_purchase: "Asset Purchase",
  return_on_investment: "Return on Investment", asset_sale: "Asset Sale", repay_debt: "Repay Debt",
  balance_adjustment: "Balance Adjustment", beginning_balance: "Beginning Balance",
};
const pad2 = (n: number) => String(n).padStart(2, "0");
// A local date ("YYYY-MM-DD") at h:m:s as RFC 3339 with the device's offset
// for that date, so the range covers whole days in the viewer's time zone.
function localRFC3339(ymd: string, h: number, m: number, sec: number) {
  const [y, mo, d] = ymd.split("-").map(Number);
  const t = new Date(y, mo - 1, d, h, m, sec);
  const off = -t.getTimezoneOffset();
  const sign = off >= 0 ? "+" : "-";
  return `${t.getFullYear()}-${pad2(t.getMonth() + 1)}-${pad2(t.getDate())}T${pad2(h)}:${pad2(m)}:${pad2(sec)}` +
    `${sign}${pad2(Math.floor(Math.abs(off) / 60))}:${pad2(Math.abs(off) % 60)}`;
}
const negText = App.fmtBalance;
// Money in or out with its sign (issue #280); none on zero, "" when there is no amount.
const signedAmount = (v: string | null, sign: "+" | "−") => (App.isZero(v) ? "" : sign) + App.fmtAmount(v);
function rangeText(from: string, to: string) {
  // "06 Oct 2026": the date part of the app's DD MMM YYYY HH:mm format.
  const day = (v: string) => App.fmtDay(v);
  if (from && to) return `${day(from)} – ${day(to)}`;
  if (from) return `from ${day(from)}`;
  if (to) return `until ${day(to)}`;
  return "all time";
}

let detailUID = "";

async function enterDetail(params: RouteParams, query: URLSearchParams) {
  detailUID = params.uid ?? "";
  // URL range, else the range last applied on a transaction list (24 h),
  // else the current month (issue #183).
  const range = App.dateFilter(query);
  $input("#bd-from").value = range.from;
  $input("#bd-to").value = range.to;
  $("#bd-title").textContent = "Balance";
  $("#bd-meta").textContent = "";
  $link("#bd-edit").hidden = true;
  $link("#bd-add-tx").hidden = true;
  // Back from editing one of its transactions (or the balance itself).
  const highlight = App.takeFlash(["transactions", "balances"], "balance-detail");
  return loadDetail(highlight);
}

async function loadDetail(highlightUID?: string | null) {
  const my = ++gen;
  const uid = detailUID;
  const from = $input("#bd-from").value, to = $input("#bd-to").value;
  bdBody.replaceChildren();
  if (from && to && from > to) {
    bdStatus.textContent = "“To” must not be earlier than “From”.";
    return;
  }
  bdStatus.textContent = "Loading…";
  const q = new URLSearchParams({ balance_uid: uid });
  if (from) q.set("from", localRFC3339(from, 0, 0, 0));
  if (to) q.set("to", localRFC3339(to, 23, 59, 59));
  let res: Response, body: Reply<BalanceTransactionsReport>;
  try {
    [res] = await Promise.all([fetch("/api/reports/balance-transactions?" + q), App.loadCurrencies()]);
    body = await res.json().catch(() => ({}));
  } catch (err) {
    if (my === gen) bdStatus.textContent = "Network error: " + errText(err);
    return;
  }
  if (my !== gen) return;
  if (!res.ok) {
    bdStatus.textContent = res.status === 404 ? "This balance does not exist (it may have been deleted)."
      : (body.fields && Object.values(body.fields).join("; ")) || body.error || `Could not load transactions (${res.status})`;
    return;
  }
  renderDetail(body, from, to, highlightUID);
}

function renderDetail(body: BalanceTransactionsReport, from: string, to: string, highlightUID?: string | null) {
  const b = body.balance;
  const liability = b.kind === "liability";
  const what = liability ? "Debt" : "Balance";
  document.title = `${b.name} · Expense Log`;
  $("#bd-title").textContent = b.name;
  $("#bd-meta").textContent = `${TYPE_NAME[b.type] || b.type}${b.hidden ? " (hidden)" : ""} · ${App.currencyText(b.currency)} · ` +
    `${what} now ${negText(b.amount)}`;
  const edit = $link("#bd-edit");
  edit.href = `/balances/${encodeURIComponent(b.uid)}/edit`;
  edit.hidden = false;
  // Add a transaction with this balance preselected (issue #235).
  const add = $link("#bd-add-tx");
  add.href = `/transactions/new?balance=${encodeURIComponent(b.uid)}`;
  add.hidden = false;
  // Share this page (issue #247), with the date range in the link.
  $button("#bd-share").hidden = false;
  $button("#bd-share").onclick = (ev) => App.share(ev.currentTarget as HTMLElement, balanceShareInfo(b, b.amount, location.href, rangeText(from, to)));

  const summary = document.createElement("dl");
  summary.className = "report-summary";
  const item = (label: string, value: string, cls?: string) => {
    const d = document.createElement("div");
    const dt = document.createElement("dt");
    dt.className = "muted";
    dt.textContent = label;
    const dd = document.createElement("dd");
    if (cls) dd.className = cls;
    dd.textContent = value;
    d.append(dt, dd);
    summary.append(d);
  };
  item("Period", rangeText(from, to));
  const amtCls = liability ? "debt-text" : "";
  item(`Opening ${what.toLowerCase()}`, negText(body.opening_amount), amtCls);
  item(liability ? "In (payments)" : "Money in", signedAmount(body.money_in, "+"), "pos-text");
  item(liability ? "Out (charges)" : "Money out", signedAmount(body.money_out, "−"));
  item(`Closing ${what.toLowerCase()}`, negText(body.closing_amount), amtCls);
  bdBody.append(summary);

  const list = (body.transactions || []).slice().reverse(); // newest first
  bdStatus.textContent = list.length === 0
    ? (from || to ? "No transactions in this period." : "No transactions use this balance yet.")
    : `${list.length} transaction${list.length === 1 ? "" : "s"}, newest first.`;
  if (!list.length) return;

  const table = document.createElement("table");
  table.className = "statement stack-table";
  table.id = "bd-table";
  const thead = document.createElement("thead");
  const hr = document.createElement("tr");
  for (const [t, cls] of [["Date", ""], ["Type", ""], ["Details", ""], ["In", "num"], ["Out", "num"], [what, "num"], ["", "col-actions"]]) {
    const th = document.createElement("th");
    th.textContent = t;
    if (cls) th.className = cls;
    if (!t) th.setAttribute("aria-label", "Actions");
    hr.append(th);
  }
  thead.append(hr);
  const tbody = document.createElement("tbody");
  for (const e of list) {
    const tr = document.createElement("tr");
    tr.dataset.uid = String(e.uid);
    if (highlightUID && e.uid === highlightUID) tr.classList.add("just-saved");
    tr.append(cell(App.fmtDateTime(e.spent_at), "time"), cell(TX_TYPE_LABEL[e.type] || e.type, "type"));
    const det = document.createElement("td");
    det.className = "details";
    const span = (text: string, cls?: string) => {
      const el = document.createElement("span");
      if (cls) el.className = cls;
      el.textContent = text;
      det.append(el);
    };
    const parts: string[] = [];
    if (e.category_name || e.category_uid) parts.push(e.category_name || "(unknown category)");
    if (e.counterparty) parts.push((e.money_in ? "from " : "to ") + e.counterparty);
    if (parts.length) span(parts.join(" · "));
    if (e.currency !== b.currency) span(`${App.fmtAmount(e.amount)} ${e.currency}`, "muted foreign-amt");
    if (e.note) span(e.note, "muted note-line");
    tr.append(det);
    // Here the sign is the effect on this balance, so a transfer or debt
    // repayment has one too, unlike in the transactions list.
    // Setup rows are records, not money moving: quiet, and the column alone
    // says which way they went (issues #280, #281).
    const setup = e.type === "balance_adjustment" || e.type === "beginning_balance";
    if (setup) tr.classList.add("setup-row");
    tr.append(cell(setup ? App.fmtAmount(e.money_in) : signedAmount(e.money_in, "+"), setup ? "num" : "num pos-text"));
    tr.append(cell(setup ? App.fmtAmount(e.money_out) : signedAmount(e.money_out, "−"), "num"));
    tr.append(cell(negText(e.amount_after), liability ? "num debt-text" : "num"));
    const actions = document.createElement("td");
    actions.className = "actions-cell";
    // One actions menu (issue #276); Delete is on the edit page.
    actions.append(App.rowMenu({
      editHref: `/transactions/${encodeURIComponent(e.uid)}/edit`,
      shareInfo: () => entryShareInfo(e, b),
      label: `Actions for ${e.amount} ${e.currency}${e.note ? ", " + e.note : ""}`,
    }));
    tr.append(actions);
    tbody.append(tr);
  }
  table.append(thead, tbody);
  App.labelCells(table);
  const wrap = document.createElement("div");
  wrap.className = "table-wrap";
  wrap.append(table);
  bdBody.append(wrap);
}

// What the Share buttons (issue #247) hand over for a balance (url: its
// transactions page, by default without a date range).
function balanceShareInfo(b: Balance | ReportBalanceRef, amount: string | null, url?: string, period?: string): ShareInfo {
  const liability = b.kind === "liability";
  const parts = [TYPE_NAME[b.type] || b.type, b.currency, `${liability ? "debt" : "balance"} ${negText(amount)}`];
  if (period) parts.push(`period: ${period}`);
  const uid = encodeURIComponent(b.uid);
  return {
    summary: `Balance “${b.name}” (${parts.join(" · ")})`,
    kind: "Balance", uid: b.uid,
    api: `/api/balances/${uid}`, mcp: "get_balance",
    url: url || `${location.origin}/balances/${uid}`,
  };
}

// A transaction on a balance's page, for its Share button.
function entryShareInfo(e: ReportBalanceEntry, b: ReportBalanceRef): ShareInfo {
  const parts = [`${e.amount} ${e.currency}`, App.fmtDateTime(e.spent_at), `on “${b.name}”`];
  if (e.counterparty) parts.push((e.money_in ? "from " : "to ") + e.counterparty);
  if (e.category_name) parts.push(e.category_name);
  if (e.note) parts.push(`“${e.note}”`);
  const uid = encodeURIComponent(e.uid);
  return {
    summary: `${TX_TYPE_LABEL[e.type] || e.type} transaction: ${parts.join(" · ")}`,
    kind: "Transaction", uid: e.uid,
    api: `/api/transactions/${uid}`, mcp: "get_transaction",
    url: `${location.origin}/transactions/${uid}/edit`,
  };
}

function applyDetailFilter() {
  App.rememberDateFilter($input("#bd-from").value, $input("#bd-to").value);
  const q = new URLSearchParams();
  if ($input("#bd-from").value) q.set("from", $input("#bd-from").value);
  if ($input("#bd-to").value) q.set("to", $input("#bd-to").value);
  App.replaceQuery(q.toString());
  $("#flash-balance-detail").hidden = true;
  loadDetail();
}

// ---- Init ----------------------------------------------------------------

typeSel.addEventListener("change", syncTypeFields);
Combobox.enhance($select("#b-currency")); // issue #25: searchable currency
form.addEventListener("submit", submit);
$button("#b-cancel-btn").addEventListener("click", cancelForm);
$button("#b-delete-btn").addEventListener("click", deleteFromForm);
syncTypeFields();

// "Show hidden" lives in the URL (?hidden=1) so it survives edits and reloads.
showHidden.addEventListener("change", () => {
  App.replaceQuery(showHidden.checked ? "hidden=1" : "");
  $("#flash-balances").hidden = true;
  loadBalances();
});
App.route("/balances", {
  view: "#view-balances", section: "balances", title: "Balances",
  enter: (_params, query) => {
    showHidden.checked = query.get("hidden") === "1";
    return loadBalances(App.takeFlash("balances"));
  },
});
$form("#bd-filter-form").addEventListener("submit", (ev) => { ev.preventDefault(); applyDetailFilter(); });
$button("#bd-clear").addEventListener("click", () => {
  $input("#bd-from").value = "";
  $input("#bd-to").value = "";
  applyDetailFilter();
});
// Registered after /balances/new so "new" is never taken for a uid.
const formRoute = { view: "#view-balance-form", section: "balances", enter: enterForm, onEscape: cancelForm };
App.route("/balances/new", { ...formRoute, title: "Add balance" });
App.route("/balances/:uid/edit", { ...formRoute, title: "Edit balance" });
App.route("/balances/:uid", {
  view: "#view-balance-detail", section: "balances", title: "Balance", enter: enterDetail,
  onEscape: () => App.returnToList(LIST),
});
