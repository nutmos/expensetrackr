// The received amount of a cross-currency transfer (docs/exchange-rates.md).
// Until the user types it, it is a preview at the market rate, and the server
// converts; a typed amount is sent as to_amount. Under it: the rates in both
// directions (display only, never sent).
import type { ConversionRate, ExchangeRate, Transaction } from "../../../api";
import { currencyText } from "../../../lib/currencies";
import { isZero } from "../../../lib/decimal";
import { $, $button, $input, titledSpan } from "../../../lib/dom";
import { errText, getJSON, requestTracker } from "../../../lib/request";
import { balanceByUID } from "../data";
import { convert, rateLines, ratesFromAmounts } from "../rates";
import type { CurrencyPair } from "../rates";
import { amountInput, currencySelect, currentType, destinationSelect, sourceSelect } from "./fields";
import { dayInput } from "./spent-at";

/** A market rate loaded for the form; day: the date it was asked for. */
interface Quote extends CurrencyPair {
  rate: string;
  date: string;
  day: string;
  source: ExchangeRate["source"];
}

const field = $("#fx-field");
const receivedInput = $input("#to_amount");
const marketRateBtn = $button("#fx-reset");

let isTyped = false; // by the user
// Lets an amount change convert again at once instead of waiting for a lookup.
let lastQuote: Quote | null = null;
const lookups = requestTracker();
let lookupTimer: number | undefined;

/** The currencies of a transfer between two; null when nothing is converted. */
export function transferPair(): CurrencyPair | null {
  if (currentType() !== "transfer") return null;
  const source = balanceByUID(sourceSelect.value), destination = balanceByUID(destinationSelect.value);
  if (!source || !destination) return null;
  const from = (currencySelect.value || source.currency).toUpperCase();
  return from === destination.currency ? null : { from, to: destination.currency };
}

/** The amount to send: only a typed one. */
export const typedReceivedAmount = (): string | null => (isTyped && transferPair() ? receivedInput.value.trim() : null);

export function resetReceivedAmount(): void {
  isTyped = false;
  lastQuote = null;
  receivedInput.value = "";
  showRates(null);
}

// ---- Display ---------------------------------------------------------------

function setRateLine(text: string) { $("#fx-rate").textContent = text; }

function showRates(rates: ConversionRate[] | null) {
  const box = $("#fx-conv");
  const lines = field.hidden ? [] : rateLines(rates);
  box.replaceChildren(...lines.map(({ text, full }) => titledSpan("fx-conv-line", text, full)));
  box.hidden = !lines.length;
}

/** "ECB" or "currency-api": who published a fetched rate. */
const publisherName = (source: string | null) => (source === "currency_api" ? "currency-api" : "ECB");
const marketRateText = (source: string | null, date: string | null, { from, to }: CurrencyPair, rate: string | null) =>
  `${publisherName(source)} market rate of ${date} (1 ${from} = ${rate} ${to})`;

function showTypedRates(pair: CurrencyPair) {
  const rates = ratesFromAmounts(pair, amountInput.value, receivedInput.value);
  setRateLine(rates ? "Rates from your amounts:" : `Enter the amount received in ${pair.to}.`);
  marketRateBtn.hidden = false;
  showRates(rates);
}

function applyQuote(pair: CurrencyPair, { rate, date, source }: Quote) {
  const converted = convert(amountInput.value, rate, pair);
  receivedInput.value = isZero(converted) ? "" : converted!;
  setRateLine(marketRateText(source, date, pair, rate) + ":");
  showRates(ratesFromAmounts(pair, amountInput.value, receivedInput.value));
}

/** Shows a saved conversion as the API returned it. */
export function showSavedConversion({ to_amount, to_currency, currency, rate_source, rate_date, exchange_rate, conversion_rates }: Transaction): void {
  if (!to_amount || !to_currency) return;
  // It is kept unless the amount, date or balances change (then the market
  // rate is looked up again) or the received amount is edited.
  clearTimeout(lookupTimer);
  lookups.cancel();
  isTyped = rate_source === "manual";
  field.hidden = false;
  $("#fx-currency").textContent = currencyText(to_currency);
  receivedInput.value = to_amount;
  marketRateBtn.hidden = !isTyped;
  setRateLine(isTyped ? "Rates from your amounts:"
    : marketRateText(rate_source, rate_date, { from: currency, to: to_currency }, exchange_rate) + "; effective rates:");
  showRates(conversion_rates);
}

// ---- Updates ---------------------------------------------------------------

/** Shows or hides the field and refreshes the preview. */
export function updateReceivedAmount({ immediate = false } = {}): void {
  const pair = transferPair();
  field.hidden = !pair;
  clearTimeout(lookupTimer);
  if (!pair) {
    lookups.cancel();
    showRates(null);
    return;
  }
  $("#fx-currency").textContent = currencyText(pair.to);
  if (isTyped) {
    showTypedRates(pair);
    return;
  }
  marketRateBtn.hidden = true;
  if (lastQuote && lastQuote.from === pair.from && lastQuote.to === pair.to && lastQuote.day === dayInput.value) {
    // Same pair and date as the rate already loaded: convert right away.
    lookups.cancel();
    applyQuote(pair, lastQuote);
    return;
  }
  showRates(null);
  lookupTimer = setTimeout(() => lookUpRate(pair), immediate ? 0 : 300);
}

/** What the market rate depends on changed: a typed amount stays. */
export function refreshMarketRate(options?: { immediate: boolean }): void {
  if (!isTyped) updateReceivedAmount(options);
}

/**
 * Changing a balance or the currency goes back to the market rate (like the
 * API: a PUT without to_amount looks it up again).
 */
export function useMarketRate(options?: { immediate: boolean }): void {
  isTyped = false;
  updateReceivedAmount(options);
}

async function lookUpRate(pair: CurrencyPair) {
  const isCurrent = lookups.begin();
  const day = dayInput.value;
  setRateLine("Looking up the exchange rate…");
  try {
    const { res, body } = await getJSON<ExchangeRate>("/api/exchange-rates?" + new URLSearchParams({ ...pair, ...(day ? { date: day } : {}) }));
    if (!isCurrent() || isTyped) return;
    if (!res.ok) {
      receivedInput.value = "";
      showRates(null);
      setRateLine((res.status === 422 ? `No market rate for ${pair.from} → ${pair.to}.` : "The exchange-rate service is unavailable.") + " Enter the amount received.");
      return;
    }
    lastQuote = { ...pair, rate: body.rate, date: body.date, source: body.source, day };
    applyQuote(pair, lastQuote);
  } catch (err) {
    if (isCurrent()) setRateLine("Could not load the exchange rate: " + errText(err));
  }
}

// ---- Init ------------------------------------------------------------------

receivedInput.addEventListener("input", () => {
  isTyped = true;
  lookups.cancel();
  const pair = transferPair();
  if (pair) showTypedRates(pair);
});
marketRateBtn.addEventListener("click", () => useMarketRate({ immediate: true }));
