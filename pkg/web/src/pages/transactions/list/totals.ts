// Spent and received, per currency, of the rows in the list. Exact, from the
// API's minor units.
import type { CategoryType, Transaction } from "../../../api";
import { currencyText } from "../../../lib/currencies";
import { decimalPlaces, fromMinor } from "../../../lib/decimal";
import { $, el } from "../../../lib/dom";
import { fmtAmount } from "../../../lib/format";

/** The totals of one currency, in minor units. */
interface CurrencySums {
  places: number;
  expense: bigint;
  income: bigint;
}

// What a transaction adds to the totals: returns on investment count as
// income, the interest and fees of a debt repayment as spent, the gain of an
// asset sale as received and its loss as spent. Transfers, asset purchases,
// the principal of debt repayments and asset sales, balance adjustments
// (manual corrections) and beginning balances don't count.
function countedPart(transaction: Transaction): { kind: CategoryType; minor: bigint } | null {
  switch (transaction.type || "expense") {
    case "expense": return { kind: "expense", minor: BigInt(transaction.amount_minor) };
    case "income":
    case "return_on_investment": return { kind: "income", minor: BigInt(transaction.amount_minor) };
    case "repay_debt": {
      const charges = BigInt(transaction.interest_amount_minor || 0) + BigInt(transaction.fee_amount_minor || 0);
      return charges ? { kind: "expense", minor: charges } : null;
    }
    case "asset_sale": {
      const gainLoss = BigInt(transaction.gain_loss_minor || 0);
      if (!gainLoss) return null;
      return gainLoss < 0n ? { kind: "expense", minor: -gainLoss } : { kind: "income", minor: gainLoss };
    }
    default: return null;
  }
}

/** The totals by currency; only: count just this kind. */
export function sumByCurrency(transactions: Transaction[], only?: CategoryType): Map<string, CurrencySums> {
  const sums = new Map<string, CurrencySums>();
  for (const transaction of transactions) {
    const part = countedPart(transaction);
    if (!part || (only && part.kind !== only)) continue;
    const sum = sums.get(transaction.currency) || { places: decimalPlaces(transaction.amount), expense: 0n, income: 0n };
    sum[part.kind] += part.minor;
    sums.set(transaction.currency, sum);
  }
  return sums;
}

/** "−8,680.00": a total with its sign, none on zero. */
export const totalText = (sign: "+" | "−", minor: bigint, places: number): string => (minor ? sign : "") + fmtAmount(fromMinor(minor, places));

function totalItem(label: string, amount: string, className = "") {
  const item = el("span", "totals-item");
  item.append(el("span", "muted", label + " "), el("strong", className, amount));
  return item;
}

/** One line per currency: "🇹🇭 THB  Spent 8,680.00  Received 66,200.00". */
export function renderTotals(transactions: Transaction[], planned: boolean): void {
  const sums = sumByCurrency(transactions);
  const lines = [...sums].map(([currency, { places, expense, income }]) => {
    const line = el("div", "totals-row");
    line.append(
      el("span", "totals-cur", currencyText(currency)),
      totalItem(planned ? "Planned spending" : "Spent", totalText("−", expense, places)),
      totalItem(planned ? "Planned income" : "Received", totalText("+", income, places), income ? "amt-income" : ""),
    );
    return line;
  });
  const title = el("div", "totals-title", planned ? "Planned totals, not recorded yet" : "Totals of the loaded rows");
  title.title = "Transfers, asset purchases, the principal of debt repayments and asset sales, balance adjustments and beginning balances are excluded; returns on investment and asset sale gains count as received, debt interest and fees and asset sale losses as spent.";
  $("#totals").replaceChildren(...(lines.length ? [title, ...lines] : []));
}
