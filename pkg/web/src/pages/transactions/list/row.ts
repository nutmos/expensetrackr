// One row of the transactions list.
import type { Transaction } from "../../../api";
import { currencyText } from "../../../lib/currencies";
import { fmtDateTime, fmtTime } from "../../../lib/dates";
import { isNegative, isZero, withoutSign } from "../../../lib/decimal";
import { cell, el, titledSpan } from "../../../lib/dom";
import { fmtAmount } from "../../../lib/format";
import { TRANSACTION_TYPE_LABEL, isServerRecorded } from "../../../lib/labels";
import { transactionShareInfo } from "../../../lib/share";
import { actionsCell, rowMenu } from "../../../widgets/row-menu";
import { rateLines } from "../rates";
import { accountText, categoryName, categoryText, directionSign } from "../text";

const typeOf = (transaction: Transaction) => transaction.type || "expense";
const isPlanned = ({ status }: Transaction) => status === "planned";
const isCrossCurrency = ({ to_amount, to_currency }: Transaction) => !!(to_amount && to_currency);

// The sign of an amount in the list (issue #280): − for money out, + for
// money in, none when money only moves between balances. A beginning balance
// is a starting point, so it has a sign only when it is below zero; an
// adjustment keeps its sign, the only thing that says which way it went.
// Zero has no sign.
function amountSign(transaction: Transaction) {
  if (isZero(transaction.amount)) return "";
  switch (typeOf(transaction)) {
    case "expense": return "−";
    case "income": case "return_on_investment": return "+";
    case "balance_adjustment": return directionSign(transaction) || "+";
    case "beginning_balance": return directionSign(transaction);
    default: return "";
  }
}

// ---- Amount cell -----------------------------------------------------------

function spansIn(className: string, texts: string[]) {
  const box = el("div", className);
  box.append(...texts.map((text) => el("span", "", text)));
  return box;
}

// "1,000.00 THB" / "→ 39.70 SGD" (each kept on one line, may wrap between
// them), then both rates from the API's conversion_rates.
function convertedAmounts(transaction: Transaction) {
  const { amount, currency, to_amount, to_currency, conversion_rates, rate_source } = transaction;
  const rates = rateLines(conversion_rates).map(({ text }) => text);
  if (rates.length && isPlanned(transaction) && rate_source !== "manual") rates.push("estimate");
  return [
    spansIn("fx-amounts", [`${fmtAmount(amount)} ${currency}`, `→ ${fmtAmount(to_amount)} ${to_currency}`]),
    ...(rates.length ? [spansIn("fx-rates", rates)] : []),
  ];
}

function rateTitle({ rate_source, rate_date, currency, to_currency, exchange_rate, conversion_rates }: Transaction) {
  const rate = `1 ${currency} = ${exchange_rate} ${to_currency}`;
  const source = rate_source === "manual" ? "Amount received entered by hand"
    : rate_source === "currency_api" ? `Rate of ${rate_date} from the currency-api: ${rate}`
    : `ECB rate of ${rate_date} via Frankfurter: ${rate}`;
  return [source, ...rateLines(conversion_rates).map(({ full }) => full)].join("\n");
}

const amountNote = (text: string, title: string) => titledSpan("foreign-amt", text, title);

// Reference only: not part of any total.
function foreignNote({ foreign_amount, foreign_currency }: Transaction) {
  if (!foreign_amount || !foreign_currency) return null;
  return amountNote(`${fmtAmount(foreign_amount)} ${foreign_currency}`,
    `Foreign currency amount (for reference; not counted in balances or totals): ${foreign_amount} ${foreign_currency}`);
}

// Debt repayment charges: paid on top of the principal (the amount).
function chargesNote({ amount, currency, interest_amount, fee_amount }: Transaction) {
  const charges = [interest_amount && `${fmtAmount(interest_amount)} interest`, fee_amount && `${fmtAmount(fee_amount)} fees`].filter(Boolean);
  if (!charges.length) return null;
  return amountNote("+ " + charges.join(" + "),
    `Principal ${amount} ${currency}, paid on top: ${charges.join(", ")} (counted as spent)`);
}

function closedNote(transaction: Transaction) {
  if (!transaction.close_account) return null;
  const planned = isPlanned(transaction);
  return amountNote(planned ? "closes the account" : "account closed",
    `Last repayment: the card or loan ${planned ? "will be" : "was"} closed (hidden from balances)`);
}

// Asset sale: the principal is the amount; the gain or loss changes what the
// account received.
function saleNote({ amount, currency, gain_loss, entire_asset_sale }: Transaction) {
  if (!gain_loss && !entire_asset_sale) return null;
  const isLoss = isNegative(gain_loss || ""), size = withoutSign(gain_loss || ""), name = isLoss ? "loss" : "gain";
  return amountNote(
    [gain_loss && `${isLoss ? "−" : "+"} ${fmtAmount(size)} ${name}`, entire_asset_sale && "entire asset"].filter(Boolean).join(", "),
    `Principal ${amount} ${currency}` + (gain_loss ? `, ${name} ${size} (counted as ${isLoss ? "spent" : "received"})` : "") +
      (entire_asset_sale ? "; the whole asset was sold" : ""));
}

function recordTitle(transaction: Transaction) {
  const { type, amount, currency } = transaction, sign = directionSign(transaction);
  return type === "beginning_balance"
    ? `Beginning balance: the balance started at ${sign}${amount} ${currency}`
    : `Manual balance edit: ${sign ? "decreased" : "increased"} by ${amount} ${currency}`;
}

function amountCell(transaction: Transaction) {
  const converted = isCrossCurrency(transaction);
  const amountTd = cell(converted ? "" : amountSign(transaction) + fmtAmount(transaction.amount), "num amt-" + typeOf(transaction));
  if (converted) {
    amountTd.classList.add("fx");
    amountTd.append(...convertedAmounts(transaction));
    amountTd.title = rateTitle(transaction);
  }
  amountTd.append(...[foreignNote, chargesNote, closedNote, saleNote].flatMap((noteFor) => noteFor(transaction) ?? []));
  if (isServerRecorded(typeOf(transaction))) amountTd.title = recordTitle(transaction);
  return amountTd;
}

// ---- Other cells -----------------------------------------------------------

// The date is in the day heading; the full date and time on hover.
function timeCell({ spent_at }: Transaction) {
  const timeTd = cell(fmtTime(spent_at), "time");
  timeTd.title = fmtDateTime(spent_at);
  return timeTd;
}

// How a planned row becomes recorded, and in words when its date has passed.
function postingCell({ auto_post, spent_at }: Transaction) {
  const postingTd = cell("", "posting");
  postingTd.append(auto_post
    ? titledSpan("", "Automatic", "Recorded by itself on its date")
    : titledSpan("", "Manual", "Stays planned until you confirm it"));
  if (new Date(spent_at).getTime() <= Date.now()) {
    postingTd.append(" ", auto_post ? el("span", "badge past-due", "Due, not posted yet") : el("span", "badge over", "Overdue, confirm it"));
  }
  return postingTd;
}

const shareInfoOf = (transaction: Transaction) => transactionShareInfo(transaction, {
  prefix: isPlanned(transaction) ? "Planned " : "",
  sign: isServerRecorded(transaction.type) ? directionSign(transaction) || "+" : "",
  details: [accountText(transaction), categoryName(transaction.category_uid)],
});

export interface RowOptions {
  /** The row was just saved. */
  highlighted: boolean;
  /** In the planned list: has a Posting cell. */
  showsPosting: boolean;
  onConfirm: (transaction: Transaction) => void;
}

/** A row with an Edit/Share menu; a planned one can also be confirmed there. */
export function transactionRow(transaction: Transaction, { highlighted, showsPosting, onConfirm }: RowOptions): HTMLTableRowElement {
  const { uid, amount, currency, to_currency, note } = transaction;
  const type = typeOf(transaction), converted = isCrossCurrency(transaction);
  const row = el("tr");
  row.dataset.uid = uid;
  row.classList.toggle("just-saved", highlighted);
  row.classList.toggle("setup-row", isServerRecorded(type));
  row.classList.toggle("fx-row", converted);
  row.append(
    timeCell(transaction),
    cell(TRANSACTION_TYPE_LABEL[type] || type, "type type-" + type),
    amountCell(transaction),
    cell(converted ? `${currencyText(currency)} → ${currencyText(to_currency ?? "")}` : currencyText(currency), "cur"),
    cell(accountText(transaction), "acct"),
    cell(categoryText(transaction), "cat"),
    cell(note || "", "note"),
    ...(showsPosting ? [postingCell(transaction)] : []),
    // One actions menu (issue #276); Delete is on the edit page.
    actionsCell(rowMenu({
      editHref: `/transactions/${encodeURIComponent(uid)}/edit`,
      shareInfo: () => shareInfoOf(transaction),
      label: `Actions for ${amount} ${currency}${note ? ", " + note : ""}`,
      onConfirm: isPlanned(transaction) ? () => onConfirm(transaction) : undefined,
    })),
  );
  return row;
}
