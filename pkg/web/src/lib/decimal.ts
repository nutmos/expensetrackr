// Exact arithmetic on the API's decimal strings ("1050.00"), with fraction.js
// (vendor/fraction.js): no floating point, so no amount is ever off by a cent.
import { Fraction } from "../../vendor/fraction.js/fraction.mjs";

export { Fraction };

/** Whether text is an unsigned decimal, e.g. "12" or "12.50". */
export const isPlainDecimal = (text: string): boolean => /^\d+(\.\d+)?$/.test(text);
/** Whether text has a digit other than 0; an empty one counts as zero. */
export const isZero = (amount: string | number | null | undefined): boolean => !/[1-9]/.test(String(amount ?? ""));
export const isNegative = (amount: string): boolean => amount.startsWith("-");
export const withoutSign = (amount: string): string => amount.replace(/^-/, "");
export const negate = (amount: string): string => (isNegative(amount) ? amount.slice(1) : isZero(amount) ? amount : "-" + amount);

/** How many decimals an amount is written with. */
export const decimalPlaces = (amount: string): number => (amount.split(".")[1] || "").length;

const tenTo = (power: number) => (power < 0 ? new Fraction(1n, 10n ** BigInt(-power)) : new Fraction(10n ** BigInt(power)));

/** value with exactly this many decimals, rounded half up (away from zero). */
export function toDecimal(value: Fraction, places: number): string {
  const units = value.abs().mul(tenTo(places)).round();
  const digits = units.n.toString().padStart(places + 1, "0");
  const text = places ? `${digits.slice(0, -places)}.${digits.slice(-places)}` : digits;
  return value.s < 0n && units.n ? "-" + text : text;
}

/** Drops the zeros after the last decimal: "12.50" -> "12.5", "3.00" -> "3". */
export const trimZeros = (decimal: string): string => (decimal.includes(".") ? decimal.replace(/\.?0+$/, "") : decimal);

/** An amount in minor units as a decimal string: 1050n at 2 places -> "10.50". */
export const fromMinor = (minor: bigint, places: number): string => toDecimal(new Fraction(minor, 10n ** BigInt(places)), places);

/** A positive value to this many significant digits, without trailing zeros; "" for zero. */
export function toSignificant(value: Fraction, digits: number): string {
  if (value.n === 0n) return "";
  // The power of ten of the first digit; the lengths are right or one too high.
  let exponent = value.n.toString().length - value.d.toString().length;
  if (value.lt(tenTo(exponent))) exponent--;
  const places = digits - 1 - exponent;
  return trimZeros(toDecimal(value.roundTo(tenTo(-places)), Math.max(places, 0)));
}

/** The exact sum, with the most decimals of the amounts and at least minPlaces. */
export function sumDecimals(amounts: string[], minPlaces = 0): string {
  const total = amounts.reduce((sum, amount) => sum.add(amount), new Fraction(0));
  return toDecimal(total, Math.max(minPlaces, ...amounts.map(decimalPlaces)));
}
