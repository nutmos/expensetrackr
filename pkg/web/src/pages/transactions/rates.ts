// Exchange-rate maths and texts for cross-currency transfers
// (docs/exchange-rates.md). Exact, and the same as on the server.
import type { ConversionRate } from "../../api";
import { currencyScale } from "../../lib/currencies";
import { Fraction, decimalPlaces, isPlainDecimal, isZero, toDecimal, toSignificant } from "../../lib/decimal";

/** The currencies of a cross-currency transfer. */
export interface CurrencyPair {
  from: string;
  to: string;
}

const RATE_DIGITS = 10; // like the server's exchange_rate / conversion_rates
const SHOWN_DIGITS = 6; // display rounding; the full value is in the tooltip

const placesOf = (currency: string) => currencyScale(currency) ?? 2;

// An amount typed in a currency; null if it isn't a plain one, or has more decimals than the currency.
function parseAmount(text: string, currency: string): Fraction | null {
  const amount = text.trim();
  return isPlainDecimal(amount) && decimalPlaces(amount) <= placesOf(currency) ? new Fraction(amount) : null;
}

/** amount × rate, rounded half up to the destination currency's decimals. */
export function convert(amount: string, rate: string, { from, to }: CurrencyPair): string | null {
  const value = parseAmount(amount, from);
  return value && isPlainDecimal(rate) ? toDecimal(value.mul(rate), placesOf(to)) : null;
}

/** Both directions, with the server's formula: received / sent and its inverse. */
export function ratesFromAmounts({ from, to }: CurrencyPair, sentText: string, receivedText: string): ConversionRate[] | null {
  const sent = parseAmount(sentText, from), received = parseAmount(receivedText, to);
  if (!sent?.n || !received?.n) return null;
  return [
    { from, to, rate: toSignificant(received.div(sent), RATE_DIGITS) },
    { from: to, to: from, rate: toSignificant(sent.div(received), RATE_DIGITS) },
  ];
}

// A rate for display, never with fewer digits than its whole part (1 BTC = 4123456 USD).
function shownRate(rateText: string) {
  const rate = String(rateText ?? "").trim();
  if (!isPlainDecimal(rate) || isZero(rate)) return "";
  const value = new Fraction(rate);
  return toSignificant(value, Math.max(SHOWN_DIGITS, value.floor().toString().length));
}

/** "1 THB = 0.0397 SGD" and "1 SGD = 25.1889 THB", with the full rates; none when absent. */
export function rateLines(rates: ConversionRate[] | null): { text: string; full: string }[] {
  return (rates || []).filter(({ from, to, rate }) => from && to && shownRate(rate))
    .map(({ from, to, rate }) => ({ text: `1 ${from} = ${shownRate(rate)} ${to}`, full: `1 ${from} = ${rate} ${to}` }));
}
