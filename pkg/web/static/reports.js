// Reports page (issue #136): /reports/<id>, read-only summaries drawn as
// horizontal bar charts (plain DOM; bar widths set through el.style, which
// the Content Security Policy allows). Each currency is its own section;
// income & expenses and assets & liabilities also start with an "All
// currencies" section converted into the base currency (issue #245).
//
// To add a report: add it to REPORTS (id = the API's report id, the URL is
// /reports/<id>), add its #report-<id> block to index.html and its id to
// report.Catalog in pkg/report.
(function () {
  "use strict";

  const { $, fmtAmount } = App;

  const REPORTS = [
    { id: "income-expense", title: "Income & expenses", enter: enterIncomeExpense },
    { id: "assets-liabilities", title: "Assets & liabilities", enter: enterAssetsLiabilities },
    { id: "balance-transactions", title: "Balance transactions", enter: enterBalanceTransactions },
    { id: "budgets", title: "Budgets", enter: enterBudgets },
  ];

  const TX_TYPE_LABEL = {
    expense: "Expense", income: "Income", transfer: "Transfer", asset_purchase: "Asset purchase",
    return_on_investment: "Return on investment", repay_debt: "Repay debt", balance_adjustment: "Balance adjustment", beginning_balance: "Beginning balance",
  };
  const TYPE_GROUP = {
    payment_account: "Payment accounts", credit_card: "Credit cards",
    other_asset: "Other assets", other_liability: "Other liabilities",
  };

  const TYPE_LABEL = {
    payment_account: "Payment account", credit_card: "Credit card",
    other_asset: "Other asset", other_liability: "Other liability",
  };

  const bodyEl = $("#report-body");
  const statusEl = $("#report-status");
  let gen = 0; // ignores responses of a report page we already left

  // ---- Small helpers ---------------------------------------------------------

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }

  const pad = (n) => String(n).padStart(2, "0");
  const ymd = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  const isYMD = (s) => /^\d{4}-\d{2}-\d{2}$/.test(s || "");

  // Amounts are exact decimal strings from the API; Number() is used only to
  // size the bars.
  const num = (s) => Math.abs(Number(s)) || 0;
  const isNeg = (s) => String(s).startsWith("-");
  const isZero = (s) => !/[1-9]/.test(String(s));
  const signed = (s) => (isNeg(s) ? "−" + fmtAmount(String(s).slice(1)) : isZero(s) ? fmtAmount(s) : "+" + fmtAmount(s));

  // A horizontal bar chart. rows: [{label, sub, amount, cls, note}]; bars are
  // sized against the largest |amount| (or opts.max). A negative amount
  // (overdrawn account, card in credit) is drawn hatched.
  function barChart(rows, opts = {}) {
    const chart = el("div", "bar-chart");
    if (opts.label) chart.setAttribute("aria-label", opts.label);
    chart.setAttribute("role", "list");
    const max = opts.max || Math.max(0, ...rows.map((r) => num(r.amount)));
    for (const r of rows) {
      const row = el("div", "bar-row");
      row.setAttribute("role", "listitem");
      const label = el("div", "bar-label");
      label.append(el("span", "bar-name", r.label));
      if (r.sub) label.append(el("span", "bar-sub muted", r.sub));
      const track = el("div", "bar-track");
      const fill = el("div", "bar-fill " + (r.cls || "") + (isNeg(r.amount) ? " bar-neg" : ""));
      const pct = max > 0 ? (num(r.amount) / max) * 100 : 0;
      fill.style.width = (pct > 0 && pct < 0.5 ? 0.5 : pct) + "%";
      track.append(fill);
      const value = el("div", "bar-value");
      value.append(el("span", "bar-amount", (isNeg(r.amount) ? "−" + fmtAmount(String(r.amount).slice(1)) : fmtAmount(r.amount))));
      if (r.note) value.append(el("span", "bar-note muted", r.note));
      row.title = `${r.label}${r.sub ? " (" + r.sub + ")" : ""}: ${r.amount}${r.note ? " · " + r.note : ""}`;
      row.append(label, track, value);
      chart.append(row);
    }
    return chart;
  }

  function currencySection(code) {
    const sec = el("section", "report-currency");
    sec.append(el("h3", "report-cur", App.currencyText(code)));
    return sec;
  }

  // Where rates came from, for the notes under converted amounts.
  const RATE_SOURCES = { frankfurter: "European Central Bank via Frankfurter", currency_api: "currency-api" };

  // "1 USD = 33.615 THB (2026-10-06)" per pair; a pair converted at several
  // daily rates is summarized as its range ("1 USD = 33.1–34.0 THB, 12
  // daily rates from 2026-10-01 to 2026-10-31"). Then the sources.
  function ratesText(rates) {
    const pairs = new Map();
    for (const r of rates) {
      const k = `${r.from} ${r.to}`;
      if (!pairs.has(k)) pairs.set(k, []);
      pairs.get(k).push(r);
    }
    const parts = [];
    for (const list of pairs.values()) {
      const { from, to } = list[0];
      if (list.length === 1) {
        parts.push(`1 ${from} = ${list[0].rate} ${to} (${list[0].date})`);
        continue;
      }
      const byRate = [...list].sort((a, b) => Number(a.rate) - Number(b.rate));
      const dates = list.map((r) => r.date).sort();
      const lo = byRate[0].rate, hi = byRate[byRate.length - 1].rate;
      parts.push(`1 ${from} = ${lo === hi ? lo : `${lo}–${hi}`} ${to} (${list.length} daily rates from ${dates[0]} to ${dates[dates.length - 1]})`);
    }
    const sources = [...new Set(rates.map((r) => RATE_SOURCES[r.source] || r.source))];
    return `${parts.join(" · ")}. Source: ${sources.join(", ")}.`;
  }

  // The "All currencies" section (issue #245): body.combined is every
  // currency converted into body.conversion.currency. Shown only when the
  // report has more than one currency, or one other than the target. When a
  // rate is missing, a note says so instead.
  function combinedSection(body, rateWhen) {
    const conv = body.conversion, list = body.currencies || [];
    if (!conv) return null;
    if (list.length === 1 && list[0].currency === conv.currency) return null;
    const sec = el("section", "report-currency report-combined");
    sec.append(el("h3", "report-cur", `All currencies · in ${App.currencyText(conv.currency)}`));
    if (!body.combined) {
      sec.append(el("p", "muted", "Can't combine currencies: " + (conv.error || "exchange rates unavailable") + "."));
      return { sec, data: null };
    }
    const rates = conv.rates || [];
    const note = el("p", "muted small report-rates",
      (rates.length ? `Converted at ${rateWhen}: ${ratesText(rates)} ` : "") +
      "The base currency can be changed in Settings.");
    return { sec, data: body.combined, note };
  }

  function netLine(label, amount) {
    const p = el("p", "report-net");
    p.append(el("span", "muted", label + " "));
    p.append(el("strong", isNeg(amount) ? "neg-text" : isZero(amount) ? "" : "pos-text", signed(amount)));
    return p;
  }

  async function fetchReport(url, myGen) {
    statusEl.textContent = "Loading…";
    bodyEl.replaceChildren();
    try {
      const res = await fetch(url);
      const body = await res.json().catch(() => ({}));
      if (myGen !== gen) return null;
      if (!res.ok) {
        statusEl.textContent = (body.fields && Object.values(body.fields).join("; ")) || body.error || `Error ${res.status}`;
        return null;
      }
      statusEl.textContent = "";
      return body;
    } catch (err) {
      if (myGen === gen) statusEl.textContent = "Network error: " + err.message;
      return null;
    }
  }

  // ---- Income & expenses -----------------------------------------------------

  // The range lives in the URL (?from=YYYY-MM-DD&to=YYYY-MM-DD, or ?all=1),
  // so it survives reloads and can be bookmarked. No query = this month.
  function presetRange(name) {
    const now = new Date();
    const y = now.getFullYear(), m = now.getMonth();
    switch (name) {
      case "this-month": return { from: ymd(new Date(y, m, 1)), to: ymd(new Date(y, m + 1, 0)) };
      case "last-month": return { from: ymd(new Date(y, m - 1, 1)), to: ymd(new Date(y, m, 0)) };
      case "this-year": return { from: ymd(new Date(y, 0, 1)), to: ymd(new Date(y, 11, 31)) };
      default: return { from: "", to: "" };
    }
  }

  function setRangeQuery(from, to, extra) {
    const q = new URLSearchParams(extra || {});
    if (from) q.set("from", from);
    if (to) q.set("to", to);
    if (!from && !to) q.set("all", "1");
    App.replaceQuery(q.toString());
  }

  async function enterIncomeExpense(query) {
    let from = isYMD(query.get("from")) ? query.get("from") : "";
    let to = isYMD(query.get("to")) ? query.get("to") : "";
    if (!from && !to && query.get("all") !== "1") {
      ({ from, to } = presetRange("this-month"));
      setRangeQuery(from, to);
    }
    $("#r-from").value = from;
    $("#r-to").value = to;
    await loadIncomeExpense();
  }

  function rangeText(from, to) {
    if (from && to) return from === to ? from : `${from} to ${to}`;
    if (from) return `since ${from}`;
    if (to) return `until ${to}`;
    return "all time";
  }

  async function loadIncomeExpense() {
    const myGen = ++gen;
    const from = $("#r-from").value, to = $("#r-to").value;
    const params = new URLSearchParams();
    App.setDateRange(params, from, to); // whole days in this device's time zone
    await App.loadCurrencies(); // currency flags
    const body = await fetchReport("/api/reports/income-expense" + (params.toString() ? "?" + params : ""), myGen);
    if (!body) return;
    const list = body.currencies || [];
    if (!list.length) {
      statusEl.textContent = `No income or expenses (${rangeText(from, to)}).`;
      return;
    }
    const heading = el("p", "report-range muted", `Period: ${rangeText(from, to)}`);
    bodyEl.append(heading);
    const comb = combinedSection(body, "the exchange rate of each day");
    if (comb) {
      if (comb.data) {
        fillFlow(comb.sec, comb.data);
        comb.sec.append(comb.note);
      }
      bodyEl.append(comb.sec);
    }
    for (const c of list) {
      const sec = currencySection(c.currency);
      fillFlow(sec, c);
      bodyEl.append(sec);
    }
  }

  // fillFlow draws one currency's income & expenses (or the combined one) into sec.
  function fillFlow(sec, c) {
    const count = (n, what) => `${n} ${what}${n === 1 ? "" : "s"}`;
    sec.append(barChart([
      { label: "Income", amount: c.income, cls: "bar-income", note: count(c.income_count, "transaction") },
      { label: "Expenses", amount: c.expense, cls: "bar-expense", note: count(c.expense_count, "transaction") },
    ], { label: `Income and expenses in ${c.currency}` }));
    sec.append(netLine("Net (income − expenses)", c.net));

    const cols = el("div", "report-cols");
    for (const [title, items, total, cls] of [
      ["Expenses by category", c.expense_by_category, c.expense, "bar-expense"],
      ["Income by category", c.income_by_category, c.income, "bar-income"],
    ]) {
      const col = el("div", "report-col");
      col.append(el("h4", "", title));
      if (!items || !items.length) {
        col.append(el("p", "group-empty", "None in this period."));
      } else {
        const t = num(total);
        col.append(barChart(items.map((it) => ({
          label: it.category_name || (it.category_uid ? "(unknown category)" : "(no category)"),
          amount: it.amount,
          cls,
          note: (t > 0 ? `${Math.round((num(it.amount) / t) * 1000) / 10}% · ` : "") + count(it.count, "transaction"),
        })), { label: `${title} in ${c.currency}` }));
      }
      cols.append(col);
    }
    sec.append(cols);
  }

  $("#r-filter-form").addEventListener("submit", (ev) => {
    ev.preventDefault();
    const from = $("#r-from").value, to = $("#r-to").value;
    if (from && to && from > to) {
      statusEl.textContent = "“To” must not be earlier than “From”.";
      return;
    }
    setRangeQuery(from, to);
    loadIncomeExpense();
  });

  document.querySelectorAll("#r-filter-form [data-preset]").forEach((b) => {
    b.addEventListener("click", () => {
      const { from, to } = presetRange(b.dataset.preset);
      $("#r-from").value = from;
      $("#r-to").value = to;
      setRangeQuery(from, to);
      loadIncomeExpense();
    });
  });

  // ---- Assets & liabilities --------------------------------------------------

  async function enterAssetsLiabilities() {
    const myGen = ++gen;
    await App.loadCurrencies();
    const body = await fetchReport("/api/reports/assets-liabilities", myGen);
    if (!body) return;
    const list = body.currencies || [];
    if (!list.length) {
      statusEl.textContent = "No balances yet.";
      return;
    }
    const comb = combinedSection(body, "the latest exchange rates");
    if (comb) {
      if (comb.data) {
        fillPosition(comb.sec, comb.data);
        comb.sec.append(comb.note);
      }
      bodyEl.append(comb.sec);
    }
    for (const c of list) {
      const sec = currencySection(c.currency);
      fillPosition(sec, c);
      bodyEl.append(sec);
    }
  }

  // fillPosition draws one currency's assets & liabilities (or the combined one) into sec.
  function fillPosition(sec, c) {
    sec.append(barChart([
      { label: "Assets", amount: c.assets, cls: "bar-asset" },
      { label: "Liabilities", amount: c.liabilities, cls: "bar-liability" },
    ], { label: `Assets and liabilities in ${c.currency}` }));
    sec.append(netLine("Net worth (assets − liabilities)", c.net));
    sec.append(el("h4", "", "By account"));
    sec.append(barChart((c.accounts || []).map((a) => ({
      label: a.name,
      sub: TYPE_LABEL[a.type] || a.type,
      amount: a.amount,
      cls: a.kind === "liability" ? "bar-liability" : "bar-asset",
      note: [
        a.original_currency ? `${fmtNeg(a.original_amount)} ${a.original_currency}` : "",
        a.kind === "liability" ? (isNeg(a.amount) ? "in credit" : "debt") : (isNeg(a.amount) ? "overdrawn" : ""),
      ].filter(Boolean).join(" · "),
    })), { label: `Balances by account in ${c.currency}` }));
  }

  // ---- Balance transactions (issue #160) ---------------------------------------

  // ?balance=<uid>&from=YYYY-MM-DD&to=YYYY-MM-DD (or &all=1), like income &
  // expenses; no range = this month. Export PDF prints the statement (the
  // print stylesheet keeps only the report) so the browser saves it as PDF.

  const rbSel = $("#rb-balance");
  const rbExport = $("#rb-export");
  let rbReport = null; // last loaded report, for the PDF file name

  async function fillBalanceSelect(keep) {
    let list = [];
    try {
      const res = await fetch("/api/balances?include_hidden=true");
      const body = await res.json();
      if (res.ok) list = body.balances || [];
    } catch (_) { /* empty list */ }
    rbSel.replaceChildren();
    if (!list.length) {
      rbSel.append(Object.assign(document.createElement("option"), { value: "", textContent: "No balances yet" }));
      return;
    }
    for (const [type, heading] of Object.entries(TYPE_GROUP)) {
      const items = list.filter((b) => b.type === type);
      if (!items.length) continue;
      const g = document.createElement("optgroup");
      g.label = heading;
      for (const b of items) {
        g.append(Object.assign(document.createElement("option"), {
          value: b.uid, textContent: `${b.name} (${b.currency})${b.hidden ? " · hidden" : ""}`,
        }));
      }
      rbSel.append(g);
    }
    rbSel.value = list.some((b) => b.uid === keep) ? keep : list[0].uid;
  }

  async function enterBalanceTransactions(query) {
    let from = isYMD(query.get("from")) ? query.get("from") : "";
    let to = isYMD(query.get("to")) ? query.get("to") : "";
    if (!from && !to && query.get("all") !== "1") ({ from, to } = presetRange("this-month"));
    $("#rb-from").value = from;
    $("#rb-to").value = to;
    await fillBalanceSelect(query.get("balance") || "");
    rbQuery();
    await loadBalanceTransactions();
  }

  function rbQuery() {
    setRangeQuery($("#rb-from").value, $("#rb-to").value, rbSel.value ? { balance: rbSel.value } : null);
  }

  async function loadBalanceTransactions() {
    const myGen = ++gen;
    rbReport = null;
    rbExport.disabled = true;
    const uid = rbSel.value;
    if (!uid) {
      bodyEl.replaceChildren();
      statusEl.textContent = "Add a balance first.";
      return;
    }
    const from = $("#rb-from").value, to = $("#rb-to").value;
    const params = new URLSearchParams({ balance_uid: uid });
    App.setDateRange(params, from, to); // whole days in this device's time zone
    await App.loadCurrencies();
    const body = await fetchReport("/api/reports/balance-transactions?" + params, myGen);
    if (!body) return;
    rbReport = { body, from, to };
    rbExport.disabled = false;

    const b = body.balance;
    const liability = b.kind === "liability";
    const what = liability ? "Debt" : "Balance";
    const head = el("div", "report-statement-head");
    head.append(el("h3", "report-cur", `${b.name} · ${App.currencyText(b.currency)}`));
    head.append(el("p", "report-range muted",
      `${TYPE_LABEL[b.type] || b.type}${b.hidden ? " (hidden)" : ""} · Period: ${rangeText(from, to)}`));
    bodyEl.append(head);

    const summary = el("dl", "report-summary");
    const item = (label, value, cls) => {
      const d = el("div", "");
      d.append(el("dt", "muted", label), el("dd", cls || "", value));
      summary.append(d);
    };
    item(`Opening ${what.toLowerCase()}`, fmtNeg(body.opening_amount));
    item(liability ? "In (payments)" : "Money in", fmtAmount(body.money_in), "pos-text");
    item(liability ? "Out (charges)" : "Money out", fmtAmount(body.money_out), "neg-text");
    item(`Closing ${what.toLowerCase()}`, fmtNeg(body.closing_amount));
    item("Transactions", String(body.count));
    bodyEl.append(summary);

    const list = body.transactions || [];
    if (!list.length) {
      bodyEl.append(el("p", "group-empty", "No transactions in this period."));
      return;
    }
    const wrap = el("div", "table-wrap");
    const table = el("table", "statement stack-table");
    const thead = el("thead");
    const hr = el("tr");
    for (const [t, cls] of [["Date", ""], ["Type", ""], ["Details", ""], ["In", "num"], ["Out", "num"], [what, "num"]]) {
      hr.append(el("th", cls, t));
    }
    thead.append(hr);
    const tbody = el("tbody");
    for (const e of list) {
      const tr = el("tr");
      tr.append(el("td", "time", shownDate(e.spent_at)));
      tr.append(el("td", "type", TX_TYPE_LABEL[e.type] || e.type));
      const det = el("td", "details");
      const parts = [];
      if (e.category_name || e.category_uid) parts.push(e.category_name || "(unknown category)");
      if (e.counterparty) parts.push((e.money_in ? "from " : "to ") + e.counterparty);
      if (parts.length) det.append(el("span", "", parts.join(" · ")));
      if (e.currency !== b.currency) det.append(el("span", "muted foreign-amt", `${fmtAmount(e.amount)} ${e.currency}`));
      if (e.note) det.append(el("span", "muted note-line", e.note));
      tr.append(det);
      tr.append(el("td", "num pos-text", e.money_in ? fmtAmount(e.money_in) : ""));
      tr.append(el("td", "num neg-text", e.money_out ? fmtAmount(e.money_out) : ""));
      tr.append(el("td", "num", fmtNeg(e.amount_after)));
      tbody.append(tr);
    }
    const tfoot = el("tfoot");
    const fr = el("tr");
    fr.append(el("th", "", "Total"), el("th", ""), el("th", ""));
    fr.append(el("th", "num", fmtAmount(body.money_in)), el("th", "num", fmtAmount(body.money_out)), el("th", "num", fmtNeg(body.closing_amount)));
    tfoot.append(fr);
    table.append(thead, tbody, tfoot);
    App.labelCells(table);
    wrap.append(table);
    bodyEl.append(wrap);
    bodyEl.append(el("p", "muted small report-printed", `Generated ${shownDate(new Date())}`));
  }

  // "−1,234.50" for a negative decimal string, else fmtAmount.
  function fmtNeg(s) { return isNeg(s) ? "−" + fmtAmount(String(s).slice(1)) : fmtAmount(s); }

  // "DD MMM YYYY HH:mm" (12-hour on a 12-hour device) in the device's time zone (the raw value if unparsable).
  const shownDate = (v) => App.fmtDateTime(v);

  $("#rb-filter-form").addEventListener("submit", (ev) => {
    ev.preventDefault();
    const from = $("#rb-from").value, to = $("#rb-to").value;
    if (from && to && from > to) {
      statusEl.textContent = "“To” must not be earlier than “From”.";
      return;
    }
    rbQuery();
    loadBalanceTransactions();
  });
  rbSel.addEventListener("change", () => { rbQuery(); loadBalanceTransactions(); });

  document.querySelectorAll("#rb-filter-form [data-preset]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const { from, to } = presetRange(btn.dataset.preset);
      $("#rb-from").value = from;
      $("#rb-to").value = to;
      rbQuery();
      loadBalanceTransactions();
    });
  });

  // Export PDF: the browser's print dialog ("Save as PDF"); style.css's
  // print rules keep only the report. The document title is the suggested
  // file name while printing. A real PDF is made by the browser, so names and
  // notes in any script (e.g. Thai) come out right with no server-side fonts.
  rbExport.addEventListener("click", () => {
    if (!rbReport) return;
    const { body, from, to } = rbReport;
    const name = `${body.balance.name} transactions ${from || "start"} to ${to || ymd(new Date())}`
      .replace(/[\\/:*?"<>|]+/g, "-");
    const saved = document.title;
    document.title = name;
    const restore = () => {
      document.title = saved;
      window.removeEventListener("afterprint", restore);
    };
    window.addEventListener("afterprint", restore);
    window.print();
  });

  // ---- Budgets (issue #250) ----------------------------------------------------

  // The month lives in the URL (?month=YYYY-MM); no query = this month.
  const isYM = (s) => /^\d{4}-(0[1-9]|1[0-2])$/.test(s || "");
  const ym = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}`;
  function shiftMonth(month, by) {
    const [y, m] = month.split("-").map(Number);
    return ym(new Date(y, m - 1 + by, 1));
  }
  function monthTitle(month) {
    const [y, m] = month.split("-").map(Number);
    try { return new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" }); } catch (_) { return month; }
  }
  // The device's time zone: an IANA name, or its current UTC offset.
  function deviceTZ() {
    try {
      const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
      if (tz) return tz;
    } catch (_) { /* old browser */ }
    const off = -new Date().getTimezoneOffset();
    return `${off >= 0 ? "+" : "-"}${pad(Math.floor(Math.abs(off) / 60))}:${pad(Math.abs(off) % 60)}`;
  }

  async function enterBudgets(query) {
    let month = query.get("month");
    if (!isYM(month)) {
      month = ym(new Date());
      App.replaceQuery(new URLSearchParams({ month }).toString());
    }
    $("#rbu-month").value = month;
    await loadBudgets();
  }

  async function loadBudgets() {
    const myGen = ++gen;
    const month = $("#rbu-month").value;
    await App.loadCurrencies(); // currency flags
    const params = new URLSearchParams({ month, tz: deviceTZ() });
    const body = await fetchReport("/api/reports/budgets?" + params, myGen);
    if (!body) return;
    const list = body.budgets || [];
    if (!list.length) {
      statusEl.textContent = "No category has a budget yet. Edit an expense category to set its monthly budget.";
      return;
    }
    bodyEl.append(el("p", "report-range muted", `Month: ${monthTitle(body.month)}`));
    const chart = el("div", "bar-chart budget-chart");
    chart.setAttribute("role", "list");
    chart.setAttribute("aria-label", `Budgets for ${monthTitle(body.month)}`);
    for (const b of list) {
      const row = el("div", "bar-row");
      row.setAttribute("role", "listitem");
      row.dataset.uid = b.category_uid;
      const label = el("div", "bar-label");
      label.append(el("span", "bar-name", b.category_name));
      label.append(el("span", "bar-sub muted", `Budget ${fmtAmount(b.budget)} ${App.currencyText(b.currency)}`));
      const track = el("div", "bar-track");
      const value = el("div", "bar-value");
      if (b.spent === null) {
        track.classList.add("bar-unknown");
        value.append(el("span", "bar-amount", "—"));
        value.append(el("span", "bar-note muted", b.error || "exchange rate unavailable"));
        row.title = `${b.category_name}: ${b.error || ""}`;
      } else {
        const pct = b.percent || 0;
        const fill = el("div", "bar-fill " + (b.over_budget ? "bar-expense" : pct >= 80 ? "bar-warn" : "bar-income"));
        const w = Math.min(100, (num(b.spent) / (num(b.budget) || 1)) * 100);
        fill.style.width = (w > 0 && w < 0.5 ? 0.5 : w) + "%";
        track.append(fill);
        value.append(el("span", "bar-amount", `${fmtAmount(b.spent)} · ${pct}%`));
        const left = b.over_budget ? `${fmtAmount(String(b.remaining).slice(1))} over` : `${fmtAmount(b.remaining)} left`;
        value.append(el("span", "bar-note " + (b.over_budget ? "neg-text" : "muted"), left));
        row.title = `${b.category_name}: spent ${b.spent} of ${b.budget} ${b.currency} (${pct}%), ${b.count} transaction${b.count === 1 ? "" : "s"}` +
          (b.other_currencies && b.other_currencies.length ? `, incl. ${b.other_currencies.join(", ")} converted` : "");
      }
      track.setAttribute("aria-hidden", "true");
      row.append(label, track, value);
      chart.append(row);
    }
    const sec = el("section", "report-currency");
    sec.append(chart);
    bodyEl.append(sec);
    const over = list.filter((b) => b.over_budget).length;
    if (over) bodyEl.append(el("p", "report-net neg-text", `${over} categor${over === 1 ? "y is" : "ies are"} over budget.`));
    if (body.rates && body.rates.length) {
      bodyEl.append(el("p", "muted small report-rates", "Converted at the exchange rate of each day: " + ratesText(body.rates)));
    }
  }

  function showMonth(month) {
    $("#rbu-month").value = month;
    App.replaceQuery(new URLSearchParams({ month }).toString());
    loadBudgets();
  }

  $("#rbu-filter-form").addEventListener("submit", (ev) => {
    ev.preventDefault();
    const month = $("#rbu-month").value;
    if (!isYM(month)) {
      statusEl.textContent = "Pick a month.";
      return;
    }
    showMonth(month);
  });

  document.querySelectorAll("#rbu-filter-form [data-month]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const by = Number(btn.dataset.month);
      const cur = isYM($("#rbu-month").value) ? $("#rbu-month").value : ym(new Date());
      showMonth(by === 0 ? ym(new Date()) : shiftMonth(cur, by));
    });
  });

  // ---- Routes ----------------------------------------------------------------

  function renderTabs(active) {
    const nav = $("#report-tabs");
    nav.replaceChildren();
    for (const r of REPORTS) {
      const a = App.link(r.title, `/reports/${r.id}`, "report-tab" + (r.id === active ? " active" : ""));
      if (r.id === active) a.setAttribute("aria-current", "page");
      nav.append(a);
    }
  }

  function showReport(r, query) {
    renderTabs(r.id);
    document.querySelectorAll("#view-reports .report").forEach((d) => (d.hidden = d.id !== `report-${r.id}`));
    statusEl.textContent = "";
    bodyEl.replaceChildren();
    return r.enter(query);
  }

  App.route("/reports", {
    view: "#view-reports", section: "reports", title: "Reports",
    enter: () => App.navigate(`/reports/${REPORTS[0].id}`, { replace: true }),
  });
  for (const r of REPORTS) {
    App.route(`/reports/${r.id}`, {
      view: "#view-reports", section: "reports", title: r.title,
      enter: (_params, query) => showReport(r, query),
    });
  }
})();
