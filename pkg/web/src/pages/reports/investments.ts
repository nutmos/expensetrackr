// Investments (issue #497). ?balance=<uid>[,<uid>…]&hidden=1: the assets
// picked, left out while all of them are (balance= is none of them), and
// whether sold and hidden ones are offered. The figures are explained in
// docs/investment-summary.md.
import type { Balance, BalanceList, InvestmentSummaryReport, ReportInvestmentAsset, ReportInvestmentFigures, ReportInvestmentTotals } from "../../api";
import { deviceTimeZone } from "../../lib/dates";
import { $form, $input, $select, el, link, withAttributes } from "../../lib/dom";
import { countOf, fmtChange, fmtSigned } from "../../lib/format";
import { replaceQuery } from "../../lib/router";
import { addMultiselect, syncMultiselect } from "../../widgets/multiselect";
import { summaryList } from "../statement";
import { chosenUIDs, offerBalances, showDropped, uidsInURL } from "./balance-picker";
import { barChart } from "./bar-chart";
import type { Bar } from "./bar-chart";
import { netClass, netLine, ratesText, renderCurrencies } from "./currencies";
import { assetError, investmentTable, percentText } from "./investment-table";
import { getReport, loadReport, reportBody, section, setStatus, showStatus, smallNote, visits } from "./page";
import { submitOnChange } from "./range-form";

const form = $form("#ri-filter-form");
const assetSelect = $select("#ri-balance");
const hiddenCheckbox = $input("#ri-hidden");

let allAssets: Balance[] = []; // every other_asset, hidden ones included

// ---- Choosing assets -------------------------------------------------------

/** The assets the checkbox allows. */
const offeredAssets = () => allAssets.filter((asset) => hiddenCheckbox.checked || !asset.hidden);
const allChosen = () => chosenUIDs(assetSelect).length === offeredAssets().length;

/** Offers the allowed assets, with those that isChosen accepts selected. */
function offerAssets(isChosen: (uid: string) => boolean) {
  offerBalances(assetSelect, offeredAssets(), allAssets.length ? "Only sold or hidden assets" : "No assets yet");
  for (const offered of assetSelect.options) offered.selected = offered.value !== "" && isChosen(offered.value);
  syncMultiselect(assetSelect);
}

function saveQuery() {
  const query = new URLSearchParams();
  if (!allChosen()) query.set("balance", chosenUIDs(assetSelect).join(","));
  if (hiddenCheckbox.checked) query.set("hidden", "1");
  replaceQuery(query);
}

export async function enter(query: URLSearchParams) {
  const isCurrent = visits.begin();
  hiddenCheckbox.checked = query.get("hidden") === "1";
  allAssets = [];
  offerAssets(() => false);
  setStatus("Loading…");
  const { body, error } = await getReport<BalanceList>("/api/balances?include_hidden=true");
  if (!isCurrent() || !location.pathname.endsWith("/investment-summary")) return;
  if (!body) {
    setStatus(error);
    return;
  }
  allAssets = (body.balances || []).filter((balance) => balance.type === "other_asset");
  const wanted = uidsInURL(query);
  offerAssets((uid) => wanted.has(uid));
  const droppedCount = wanted.size - chosenUIDs(assetSelect).length;
  // No choice in the link, or nothing left of it: all of them.
  if (droppedCount === wanted.size && (wanted.size || !query.has("balance"))) offerAssets(() => true);
  saveQuery();
  const loaded = load();
  const isShown = visits.join();
  await loaded;
  // With no asset chosen, only above the advice to add one.
  if (!isShown() || !(chosenUIDs(assetSelect).length || reportBody.childElementCount)) return;
  showDropped(droppedCount, "An asset", "assets",
    hiddenCheckbox.checked ? "" : "Tick “Include sold and hidden assets” to report on hidden ones.");
}

// ---- Page ------------------------------------------------------------------

async function load() {
  const uids = chosenUIDs(assetSelect);
  if (!uids.length) {
    visits.cancel();
    showNothingChosen();
    return;
  }
  const params = new URLSearchParams({ tz: deviceTimeZone() });
  if (!allChosen()) params.set("balance_uid", uids.join(","));
  else if (hiddenCheckbox.checked) params.set("include_hidden", "true");
  const report = await loadReport<InvestmentSummaryReport>("/api/reports/investment-summary?" + params);
  if (!report) return;
  const assets = report.assets || [];
  if (!assets.length) {
    showStatus("No assets to report on.");
    return;
  }

  // The server counts the hidden ones only when no asset is named.
  const leftOutCount = allAssets.length - offeredAssets().length;
  if (leftOutCount) reportBody.append(smallNote(`${countOf(leftOutCount, "sold or hidden asset is", "sold or hidden assets are")} left out.`));

  // An asset's own missing rate keeps the totals from being combined too.
  const { conversion } = report;
  const conversionError = conversion?.error || assetErrors(assets) || null;
  renderCurrencies({ ...report, conversion: conversion && { ...conversion, error: conversionError } }, {
    ratesUsed: "the latest exchange rates",
    figures: (totals) => [
      ["Money put in", fmtSigned(totals.invested)], ["Current value", fmtSigned(totals.value)],
      ["Total return", returnText(totals), netClass(totals.total_return ?? "0")],
    ],
    fill: (parent, totals) => fillTotals(parent, totals, totals === report.combined
      ? assets.map((asset) => convertedReturn(asset, totals.currency))
      : assets.filter(({ balance }) => balance.currency === totals.currency).map((asset) => ({ asset, figures: asset }))),
  });

  const details = section("report-currency", "Figures by asset");
  details.append(smallNote("Each asset is in its own currency."), investmentTable(assets));
  if (report.income_rates?.length) {
    details.append(smallNote(`Returns paid in another currency are converted at the exchange rate of their day: ${ratesText(report.income_rates)}`, "report-rates"));
  }
  reportBody.append(details);
}

function showNothingChosen() {
  const count = allAssets.length;
  if (offeredAssets().length) {
    showStatus("Choose at least one asset.");
  } else if (count) {
    showStatus(`${count === 1 ? "Your only asset is" : `All ${count} of your assets are`} sold or hidden. ` +
      `Tick “Include sold and hidden assets” to see ${count === 1 ? "it" : "them"}.`);
  } else {
    showStatus("No assets yet. Add what you invest in, such as a fund, shares or gold, as a balance of type “Other asset”, then record its purchases, returns and sales.");
    reportBody.append(link("Add a balance", "/balances/new", "button"));
  }
}

// ---- Totals ----------------------------------------------------------------

/** An asset's return in the currency of a section. */
interface AssetReturn {
  asset: ReportInvestmentAsset;
  figures: ReportInvestmentFigures | null;
  /** The return in the asset's own currency, when the section is in another. */
  original?: string;
}

function convertedReturn(asset: ReportInvestmentAsset, currency: string): AssetReturn {
  const own = asset.balance.currency;
  return { asset, figures: asset.converted, original: own === currency ? "" : `${fmtChange(asset.total_return ?? "0")} ${own}` };
}

const assetErrors = (assets: ReportInvestmentAsset[]) => assets.filter((asset) => asset.error).map(assetError).join("; ");

function returnText({ total_return, return_percent }: ReportInvestmentFigures) {
  if (total_return === null) return "unavailable";
  return fmtChange(total_return) + (return_percent === null ? "" : ` (${percentText(return_percent)})`);
}

// The totals of one currency (or the combined ones), and a bar per asset.
function fillTotals(parent: HTMLElement, totals: ReportInvestmentTotals, returns: AssetReturn[]) {
  const { income } = totals;
  parent.append(
    ...totalReturn(totals, returns),
    summaryList([
      { label: "Money put in", value: fmtSigned(totals.invested) },
      { label: "Current value", value: fmtSigned(totals.value) },
      { label: "Money taken out", value: fmtSigned(totals.taken_out) },
    ]),
    el("h4", "", "Where the return came from"),
    summaryList([
      income === null ? { label: "Income", value: "Unavailable", className: "muted" } : changeItem("Income", income),
      changeItem("Sale results", totals.sale_result),
      changeItem("Value changes", totals.value_change),
    ]),
    el("h4", "", "Total return by asset"),
    // The largest gain first, down to the largest loss; unavailable ones last.
    barChart(`Total return by asset in ${totals.currency}`,
      [...returns].sort((a, b) => sortValue(b) - sortValue(a) || 0).map(returnBar), { showPlus: true }),
  );
}

const changeItem = (label: string, amount: string) => ({ label, value: fmtChange(amount), className: netClass(amount) });
const sortValue = ({ figures }: AssetReturn) => Number(figures?.total_return ?? -Infinity);

function totalReturn({ total_return, return_percent, currency }: ReportInvestmentTotals, returns: AssetReturn[]) {
  const label = "Total return (income + sale results + value changes)";
  if (total_return === null) {
    const line = el("p", "report-lead");
    line.append(el("span", "report-lead-label muted", label), " ", el("strong", "report-lead-value muted", "Unavailable"));
    const reason = el("p", "report-notice", `An exchange rate for a return is missing. ${assetErrors(returns.map(({ asset }) => asset))}.`);
    return [line, withAttributes(reason, { role: "status" })];
  }
  const line = netLine(label, total_return, currency);
  line.querySelector(".report-lead-value")?.append(" ", return_percent === null
    ? el("span", "report-lead-cur muted", "no percentage, as no money was put in")
    : el("span", `report-lead-percent ${netClass(return_percent)}`, percentText(return_percent)));
  return [line];
}

function returnBar({ asset, figures, original }: AssetReturn): Bar {
  const amount = figures?.total_return ?? null, percent = figures?.return_percent ?? null;
  return {
    label: asset.balance.name,
    sub: asset.sold ? "Sold" : asset.balance.hidden ? "Hidden" : "",
    amount,
    className: "bar-asset", // red and hatched for a loss
    note: amount === null ? "unavailable" : [percent === null ? "" : percentText(percent), original].filter(Boolean).join(" · "),
  };
}

// ---- Init ------------------------------------------------------------------

addMultiselect(assetSelect, "assets");
submitOnChange(assetSelect);
form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  saveQuery();
  load();
});
// Ticked, the sold and hidden assets join the choice; unticked, they leave it.
hiddenCheckbox.addEventListener("change", () => {
  const chosen = new Set(chosenUIDs(assetSelect));
  const hidden = new Set(allAssets.filter((asset) => asset.hidden).map(({ uid }) => uid));
  offerAssets((uid) => chosen.has(uid) || hidden.has(uid));
  form.requestSubmit();
});
