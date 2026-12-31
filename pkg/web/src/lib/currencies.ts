// Currencies (issue #25): the list, their flags and the currency dropdowns.
import type { CurrencyInfo, Me, Preferences } from "../api";
import { hasOption, option } from "./dom";
import { getJSON } from "./request";

/** The built-in fallback list has only code and name. */
type CurrencyOption = Pick<CurrencyInfo, "code" | "name"> & Partial<CurrencyInfo>;

// The list comes from GET /api/currencies (pkg/money is the source of
// truth). Fetched once; a small built-in list is used if it can't load.
const FALLBACK_CURRENCIES: CurrencyOption[] = ["AUD", "EUR", "GBP", "JPY", "MYR", "SGD", "THB", "USD"].map((code) => ({ code, name: "" }));
let loading: Promise<CurrencyOption[]> | null = null;
// By code. The flag emoji is for display only and never submitted.
const flags = new Map<string, string>();
const scales = new Map<string, number>();

async function fetchCurrencies(): Promise<CurrencyOption[]> {
  try {
    const { res, body } = await getJSON<{ currencies?: CurrencyInfo[] }>("/api/currencies");
    if (!res.ok) throw new Error(`status ${res.status}`);
    const list = body.currencies?.length ? body.currencies : FALLBACK_CURRENCIES;
    for (const { code, flag, scale } of list as CurrencyOption[]) {
      if (flag) flags.set(code, flag);
      if (Number.isInteger(scale)) scales.set(code, scale as number);
    }
    return list;
  } catch (_) {
    loading = null; // try again next time
    return FALLBACK_CURRENCIES;
  }
}

export const loadCurrencies = (): Promise<CurrencyOption[]> => (loading ??= fetchCurrencies());

/** The decimals of a currency's amounts; undefined if unknown or not loaded. */
export const currencyScale = (code: string): number | undefined => scales.get(code.toUpperCase());

/**
 * "🇹🇭 THB" for display (just "THB" if the flag is unknown or not loaded); a
 * no-break space keeps the flag on the same line as its code.
 */
export function currencyText(code: string): string {
  const flag = flags.get(code);
  return flag ? `${flag}\u00a0${code}` : code || "";
}

/**
 * Selects code in a currency <select>, adding an option if it is unknown (so
 * a stored value is never silently dropped).
 */
export function setCurrency(select: HTMLSelectElement, code: string | null | undefined): void {
  const value = (code || "").toUpperCase();
  if (value && !hasOption(select, value)) select.append(option(value, currencyText(value)));
  select.value = value;
}

/**
 * The codes the user chose in Settings plus the base currency, or null (every
 * currency) when none are chosen. Read on every call, so a change in Settings
 * applies at once.
 */
async function chosenCodes(): Promise<Set<string> | null> {
  try {
    const { res, body } = await getJSON<Me>("/api/auth/me");
    const preferences: Partial<Preferences> = (res.ok && body.preferences) || {};
    if (!preferences.currencies?.length) return null;
    return new Set([...preferences.currencies, ...(preferences.base_currency ? [preferences.base_currency] : [])]);
  } catch (_) { return null; }
}

/**
 * Fills a currency <select> with "🇹🇭 THB · Baht" style options (value = plain
 * code, so search by code or name works). With { mine: true } only the
 * currencies chosen in Settings are offered, when the user chose any; the
 * value already selected is always kept, so editing an older record never
 * loses it.
 */
export async function fillCurrencySelect(select: HTMLSelectElement, { mine = false } = {}): Promise<void> {
  const [all, chosen] = await Promise.all([loadCurrencies(), mine ? chosenCodes() : null]);
  const offered = chosen ? all.filter(({ code }) => chosen.has(code)) : all;
  const selected = select.value;
  select.replaceChildren(
    option("", "Select a currency…"),
    ...offered.map(({ code, name }) => option(code, name ? `${currencyText(code)} · ${name}` : currencyText(code))),
  );
  setCurrency(select, selected);
}
