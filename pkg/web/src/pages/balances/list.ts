// Balances: list page (/balances).
import type { Balance, BalanceList, BalanceTotals } from "../../api";
import { currencyText, loadCurrencies } from "../../lib/currencies";
import { $, $input, $table, button, cell, el, fillTable, labelCells, link, scrollable, titledSpan } from "../../lib/dom";
import type { Column } from "../../lib/dom";
import { hideFlash, setFlash, takeFlash } from "../../lib/flash";
import { countOf, fmtBalance } from "../../lib/format";
import { BALANCE_TYPES } from "../../lib/labels";
import { errText, getJSON, ifMatch, send } from "../../lib/request";
import { replaceQuery, route } from "../../lib/router";
import { actionsCell, rowMenu } from "../../widgets/row-menu";
import { balanceShareInfo } from "./share";
import { visits } from "./visits";

const listStatus = $("#b-list-status");
const groupsEl = $("#b-groups");
const totalsBody = $("#b-totals tbody");
const showHidden = $input("#b-show-hidden");

// Hide (or show again) a balance; its transactions are kept.
async function setHidden(balance: Balance, hidden: boolean) {
  const { res } = await send("POST", `/api/balances/${balance.uid}/${hidden ? "hide" : "unhide"}`, ifMatch(balance.version));
  if (res.status === 409) {
    alert(`“${balance.name}” changed after this list was loaded (for example by a transaction), so it was not ${hidden ? "hidden" : "shown"}. The list has been refreshed; check it and try again if you still want to.`);
  } else if (!res.ok && res.status !== 404) {
    alert(`${hidden ? "Hide" : "Show"} failed (${res.status})`);
  } else if (res.ok) {
    setFlash("balances", hidden
      ? `Hid “${balance.name}”. Its transactions are kept${showHidden.checked ? "" : "; tick “Show hidden” to see it again"}.`
      : `“${balance.name}” is shown again.`, balance.uid);
  }
  await loadBalances(takeFlash("balances"));
}

// An amount cell (issue #188): negatives in brackets, never red; a
// liability's debt in the debt colour, owed amounts positive.
const amountCell = (amount: string | null) => cell(fmtBalance(amount), "num");
const debtCell = (amount: string | null) => cell(fmtBalance(amount), "num debt-text");

const NAME: Column = ["Name", "col-name"], CURRENCY: Column = ["Currency", "col-cur"], ACTIONS: Column = ["", "col-actions", "Actions"];
const COLUMNS: Record<Balance["kind"], Column[]> = {
  asset: [NAME, CURRENCY, ["Balance", "num"], ACTIONS],
  liability: [NAME, CURRENCY, ["Debt", "num"], ["Limit", "num"], ["Available", "num"], ACTIONS],
};

// The name opens the balance's transactions (issue #175); the description
// sits under it.
function nameCell(balance: Balance) {
  const nameLink = link(balance.name, `/balances/${encodeURIComponent(balance.uid)}`, "balance-link");
  nameLink.title = `Show the transactions of “${balance.name}”`;
  const nameTd = el("td");
  nameTd.append(nameLink);
  if (balance.hidden) nameTd.append(titledSpan("badge hidden-badge", "hidden", "Hidden: kept with its transactions, but left out of the list and the transaction form"));
  if (balance.over_limit) nameTd.append(titledSpan("badge over", "over limit", "Debt is higher than the limit"));
  if (balance.description) nameTd.append(el("span", "muted balance-desc", balance.description));
  return nameTd;
}

function balanceRow(balance: Balance, highlightUID?: string | null) {
  const row = el("tr");
  row.dataset.uid = balance.uid;
  row.classList.toggle("just-saved", balance.uid === highlightUID);
  row.classList.toggle("is-hidden", balance.hidden);
  const isAsset = balance.kind === "asset";
  row.append(
    nameCell(balance),
    cell(currencyText(balance.currency)),
    ...(isAsset ? [amountCell(balance.balance)] : [debtCell(balance.debt), amountCell(balance.limit), amountCell(balance.available)]),
    // Delete (and Hide, offered from its dialog) is on the edit page (issue
    // #226); only a hidden balance (listed with "Show hidden") gets a button
    // here, to show it again.
    actionsCell(
      ...(balance.hidden ? [button("Show", "edit", () => setHidden(balance, false))] : []),
      rowMenu({
        editHref: `/balances/${encodeURIComponent(balance.uid)}/edit`,
        shareInfo: () => balanceShareInfo(balance, isAsset ? balance.balance : balance.debt),
        label: `Actions for ${balance.name}`,
      }),
    ),
  );
  return row;
}

// One table per balance type (issue #285): empty groups are left out (the
// "+ Add balance" link at the top adds any type), and a row's actions are one
// menu right after its amounts (as on transaction lists, issue #276).
function renderGroups(balances: Balance[], highlightUID?: string | null) {
  groupsEl.replaceChildren();
  if (balances.length) groupsEl.append(el("p", "muted small", "Select a name to see that balance's transactions."));
  for (const { id, label, kind } of BALANCE_TYPES) {
    const members = balances.filter((balance) => balance.type === id);
    if (!members.length) continue;
    const table = el("table", "balance-table");
    table.dataset.type = id;
    fillTable(table, COLUMNS[kind], members.map((balance) => balanceRow(balance, highlightUID)));
    groupsEl.append(el("h3", "", `${label} (${members.length})`), scrollable(table));
  }
}

function totalsRow(totals: BalanceTotals) {
  const row = el("tr");
  row.append(cell(currencyText(totals.currency)), amountCell(totals.assets), debtCell(totals.liabilities), amountCell(totals.net),
    amountCell(totals.credit_limit), amountCell(totals.available_credit));
  return row;
}

function renderTotals(totals: BalanceTotals[]) {
  if (totals.length) {
    totalsBody.replaceChildren(...totals.map(totalsRow));
    labelCells($table("#b-totals"));
    return;
  }
  const emptyCell = cell("No balances yet.", "muted");
  emptyCell.colSpan = 6;
  const row = el("tr");
  row.append(emptyCell);
  totalsBody.replaceChildren(row);
}

function listText({ count, balances }: BalanceList) {
  // With empty groups left out (issue #285), this line is the page's empty
  // state: say how to add one.
  if (count === 0) {
    return showHidden.checked
      ? "No balances yet. Add one with “+ Add balance”."
      : "No balances to show. Add one with “+ Add balance” (hidden balances are listed with “Show hidden”).";
  }
  const hiddenCount = balances.filter((balance) => balance.hidden).length;
  return countOf(count, "balance") + (hiddenCount ? `, ${hiddenCount} hidden.` : ".");
}

async function loadBalances(highlightUID?: string | null) {
  const isCurrent = visits.begin();
  listStatus.textContent = "Loading…";
  try {
    // Currencies (cached) too, so the list can show flags.
    const [{ res, body }] = await Promise.all([getJSON<BalanceList>("/api/balances" + (showHidden.checked ? "?include_hidden=true" : "")), loadCurrencies()]);
    if (!isCurrent()) return;
    if (!res.ok) {
      listStatus.textContent = body.error || `Failed (${res.status})`;
      return;
    }
    renderGroups(body.balances, highlightUID);
    renderTotals(body.totals);
    listStatus.textContent = listText(body);
  } catch (err) {
    if (isCurrent()) listStatus.textContent = "Failed to load balances: " + errText(err);
  }
}

// ---- Init ------------------------------------------------------------------

// "Show hidden" lives in the URL (?hidden=1) so it survives edits and reloads.
showHidden.addEventListener("change", () => {
  replaceQuery(new URLSearchParams(showHidden.checked ? { hidden: "1" } : {}));
  hideFlash("balances");
  loadBalances();
});
route("/balances", {
  view: "#view-balances", section: "balances", title: "Balances",
  enter: (_params, query) => {
    showHidden.checked = query.get("hidden") === "1";
    return loadBalances(takeFlash("balances"));
  },
});
