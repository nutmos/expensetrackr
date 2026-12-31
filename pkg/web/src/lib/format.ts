// Amounts and counts as shown on the page. Display only: requests carry the
// plain values.
import { isNegative, isZero, withoutSign } from "./decimal";

/** A decimal string from the API; empty and missing ones show as "". */
type Amount = string | number | null | undefined;

/**
 * "3361.50" -> "3,361.50" in the viewer's locale; keeps the API's digits and
 * scale. Signs (-, +, −) are kept. Empty stays empty.
 */
export function fmtAmount(amount: Amount): string {
  const text = String(amount ?? "").trim();
  const match = /^([+\-\u2212]?)(\d+(?:\.(\d+))?)$/.exec(text);
  if (!match) return text;
  const [, sign, digits, decimals = ""] = match;
  const scale = { minimumFractionDigits: decimals.length, maximumFractionDigits: decimals.length };
  try { return sign + new Intl.NumberFormat(undefined, scale).format(digits as `${number}`); } catch (_) { return text; }
}

/**
 * A balance amount (issue #188): "-1234.50" -> "(1,234.50)", accounting
 * style; a non-negative amount is fmtAmount. Colour is up to the caller
 * (assets plain, liability debts in .debt-text).
 */
export function fmtBalance(amount: Amount): string {
  const text = String(amount ?? "").trim();
  const match = /^[-\u2212](\d+(?:\.\d+)?)$/.exec(text);
  if (!match) return fmtAmount(text);
  return isZero(match[1]) ? fmtAmount(match[1]) : `(${fmtAmount(match[1])})`;
}

/** "−1,234.50" for a negative amount, else fmtAmount. */
export const fmtSigned = (amount: string): string => (isNegative(amount) ? "−" : "") + fmtAmount(withoutSign(amount));
/** The same, with "+" on a positive amount. */
export const fmtChange = (amount: string): string => (isNegative(amount) || isZero(amount) ? "" : "+") + fmtSigned(amount);

/** "1 transaction", "2 transactions"; plural when it isn't noun + "s". */
export const countOf = (count: number, noun: string, plural = noun + "s"): string => `${count} ${count === 1 ? noun : plural}`;
