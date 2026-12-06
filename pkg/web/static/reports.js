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
    { id: "balance-movement", title: "Balance movement", enter: enterBalanceMovement },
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
    const rates = (conv.rates || []).map((r) => `1 ${r.from} = ${r.rate} ${r.to} (${r.date})`);
    const note = el("p", "muted small report-rates",
      (rates.length ? `Converted at ${rateWhen} (European Central Bank via Frankfurter): ${rates.join(" · ")}. ` : "") +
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
    const comb = combinedSection(body, to && to < ymd(new Date()) ? `the exchange rates of ${to}` : "the latest exchange rates");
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

  async function fillBalanceSelect(sel, keep) {
    let list = [];
    try {
      const res = await fetch("/api/balances?include_hidden=true");
      const body = await res.json();
      if (res.ok) list = body.balances || [];
    } catch (_) { /* empty list */ }
    sel.replaceChildren();
    if (!list.length) {
      sel.append(Object.assign(document.createElement("option"), { value: "", textContent: "No balances yet" }));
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
      sel.append(g);
    }
    sel.value = list.some((b) => b.uid === keep) ? keep : list[0].uid;
  }

  async function enterBalanceTransactions(query) {
    let from = isYMD(query.get("from")) ? query.get("from") : "";
    let to = isYMD(query.get("to")) ? query.get("to") : "";
    if (!from && !to && query.get("all") !== "1") ({ from, to } = presetRange("this-month"));
    $("#rb-from").value = from;
    $("#rb-to").value = to;
    await fillBalanceSelect(rbSel, query.get("balance") || "");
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

  // ---- Balance movement (issue #246) -------------------------------------------

  // ?balance=<uid>&from=YYYY-MM-DD&to=YYYY-MM-DD (or &all=1)&interval=day|week|month,
  // like balance transactions; no range = this month, no interval = auto.
  // Drawn as an SVG line chart (built with the DOM, so the CSP needs no
  // inline styles) with a crosshair and tooltip, plus a table of the points.

  // Several balances may be picked (?balance=<uid>,<uid>,…): each gets its own
  // line on one chart, in its own currency. Hidden balances are not offered.
  const rmInterval = $("#rm-interval");
  const INTERVALS = ["auto", "day", "week", "month"];
  const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
  const SERIES_COLORS = 8; // .lc-s0 … .lc-s7
  let rmData = null; // last loaded report, redrawn on resize
  let rmObserver = null;
  let rmHasBalances = false;
  const rmMulti = Combobox.multi($("#rm-balance"), {
    placeholder: "Search balances…",
    label: "Balances",
    onChange: () => { rmQuery(); loadBalanceMovement(); },
  });

  async function fillMovementBalances(keep) {
    let list = [];
    try {
      const res = await fetch("/api/balances");
      const body = await res.json();
      if (res.ok) list = (body.balances || []).filter((b) => !b.hidden);
    } catch (_) { /* empty list */ }
    rmHasBalances = list.length > 0;
    rmMulti.setItems(Object.entries(TYPE_GROUP).map(([type, group]) => ({
      group,
      items: list.filter((b) => b.type === type).map((b) => ({ value: b.uid, text: `${b.name} (${b.currency})` })),
    })).filter((g) => g.items.length));
    rmMulti.values = keep;
    if (!rmMulti.values.length && list.length) rmMulti.values = [list[0].uid];
  }

  async function enterBalanceMovement(query) {
    let from = isYMD(query.get("from")) ? query.get("from") : "";
    let to = isYMD(query.get("to")) ? query.get("to") : "";
    if (!from && !to && query.get("all") !== "1") ({ from, to } = presetRange("this-month"));
    $("#rm-from").value = from;
    $("#rm-to").value = to;
    rmInterval.value = INTERVALS.includes(query.get("interval")) ? query.get("interval") : "auto";
    const keep = query.getAll("balance").flatMap((v) => v.split(",")).map((v) => v.trim()).filter(Boolean);
    await fillMovementBalances(keep);
    rmQuery();
    await loadBalanceMovement();
  }

  function rmQuery() {
    const extra = {};
    const uids = rmMulti.values;
    if (uids.length) extra.balance = uids.join(",");
    if (rmInterval.value !== "auto") extra.interval = rmInterval.value;
    setRangeQuery($("#rm-from").value, $("#rm-to").value, extra);
  }

  // "5 Nov 2026" from "2026-11-05" (no time zone shift).
  function dayText(s, withYear = true) {
    const [y, m, d] = s.split("-").map(Number);
    return `${d} ${MONTHS[m - 1]}${withYear ? " " + y : ""}`;
  }

  // The label of one point: its day, week or month.
  function periodText(p, interval) {
    if (interval === "day" || p.date === p.end_date) return dayText(p.date);
    if (interval === "month" && p.date.endsWith("-01")) {
      const [y, m] = p.date.split("-").map(Number);
      const last = new Date(y, m, 0).getDate();
      if (Number(p.end_date.slice(8)) === last) return `${MONTHS[m - 1]} ${y}`;
    }
    const sameYear = p.date.slice(0, 4) === p.end_date.slice(0, 4);
    return `${dayText(p.date, !sameYear)} – ${dayText(p.end_date)}`;
  }

  async function loadBalanceMovement() {
    const myGen = ++gen;
    rmData = null;
    const uids = rmMulti.values;
    if (!uids.length) {
      bodyEl.replaceChildren();
      statusEl.textContent = rmHasBalances ? "Pick one or more balances." : "Add a balance first.";
      return;
    }
    const from = $("#rm-from").value, to = $("#rm-to").value;
    await App.loadCurrencies();
    const fetchOne = (uid, f, interval) => {
      const params = new URLSearchParams({ balance_uid: uid, interval, tz: deviceTZ() });
      App.setDateRange(params, f, to); // whole days in this device's time zone
      return fetchReport("/api/reports/balance-movement?" + params, myGen);
    };
    let bodies = await Promise.all(uids.map((uid) => fetchOne(uid, from, rmInterval.value)));
    if (myGen !== gen || bodies.some((b) => !b)) return;

    // With no "From", each balance starts at its own first transaction:
    // line them up from the earliest one, with the interval that range gets.
    if (!from && bodies.length > 1) {
      const startOf = (b) => (b.points && b.points.length ? b.points[0].date : "9999-12-31");
      const widest = bodies.reduce((a, b) => (startOf(b) < startOf(a) ? b : a));
      const start = startOf(widest);
      if (start !== "9999-12-31" && bodies.some((b) => startOf(b) !== start || b.interval !== widest.interval)) {
        bodies = await Promise.all(bodies.map((b, i) => (startOf(b) === start && b.interval === widest.interval
          ? b : fetchOne(uids[i], start, widest.interval))));
        if (myGen !== gen || bodies.some((b) => !b)) return;
      }
    }
    statusEl.textContent = "";
    bodyEl.replaceChildren();

    if (bodies.length === 1) renderOneMovement(bodies[0], from, to);
    else renderManyMovements(bodies);

    const box = el("div", "line-chart");
    bodyEl.querySelector(bodies.length === 1 ? ".report-summary" : ".report-statement-head").after(box); // several: chart before the per-balance summary
    rmData = { bodies, box };
    drawMovement();
    if (bodies.length > 1) bodyEl.querySelector(".line-chart").after(movementLegend(bodies));
    if (rmObserver) rmObserver.disconnect();
    if (window.ResizeObserver) {
      let w = box.clientWidth;
      rmObserver = new ResizeObserver(() => {
        if (!rmData || rmData.box !== box || !box.isConnected) return;
        if (Math.abs(box.clientWidth - w) < 4) return;
        w = box.clientWidth;
        drawMovement();
      });
      rmObserver.observe(box);
    }
    bodyEl.append(movementTable(bodies));
  }

  function renderOneMovement(body, from, to) {
    const b = body.balance;
    const liability = b.kind === "liability";
    const what = liability ? "Debt" : "Balance";
    const points = body.points || [];
    const head = el("div", "report-statement-head");
    head.append(el("h3", "report-cur", `${b.name} · ${App.currencyText(b.currency)}`));
    const first = points[0], last = points[points.length - 1];
    const span = first ? `${dayText(first.date)} to ${dayText(last.end_date)}` : rangeText(from, to);
    head.append(el("p", "report-range muted",
      `${TYPE_LABEL[b.type] || b.type}${b.hidden ? " (hidden)" : ""} · Period: ${span} · ` +
      `${points.length} ${body.interval}${points.length === 1 ? "" : "s"}`));
    bodyEl.append(head);

    const summary = el("dl", "report-summary");
    const item = (label, value, cls) => {
      const d = el("div", "");
      d.append(el("dt", "muted", label), el("dd", cls || "", value));
      summary.append(d);
    };
    item(`Opening ${what.toLowerCase()}`, fmtNeg(body.opening_amount));
    item(`Closing ${what.toLowerCase()}`, fmtNeg(body.closing_amount));
    item("Change", changeText(body), changeClass(body));
    item("Lowest", `${fmtNeg(body.low.amount)} (${dayText(body.low.date)})`);
    item("Highest", `${fmtNeg(body.high.amount)} (${dayText(body.high.date)})`);
    item("Transactions", String(body.count));
    bodyEl.append(summary);
  }

  const changeText = (body) => (body.balance.kind === "liability" ? signed(negate(body.net)) : signed(body.net));
  const changeClass = (body) => (isZero(body.net) ? "" : isNeg(body.net) ? "neg-text" : "pos-text");

  // Several balances: a heading and one summary row per balance.
  function renderManyMovements(bodies) {
    const points = bodies[0].points || [];
    const head = el("div", "report-statement-head");
    head.append(el("h3", "report-cur", `${bodies.length} balances`));
    const first = points[0], last = points[points.length - 1];
    const span = first ? `${dayText(first.date)} to ${dayText(last.end_date)}` : rangeText($("#rm-from").value, $("#rm-to").value);
    head.append(el("p", "report-range muted",
      `Period: ${span} · every ${bodies[0].interval} · each balance in its own currency; a liability's line is its debt`));
    bodyEl.append(head);

    const wrap = el("div", "table-wrap");
    const table = el("table", "statement stack-table");
    const hr = el("tr");
    for (const [t, cls] of [["Balance", ""], ["Opening", "num"], ["Closing", "num"], ["Change", "num"],
      ["Lowest", "num"], ["Highest", "num"], ["Transactions", "num"]]) hr.append(el("th", cls, t));
    const thead = el("thead");
    thead.append(hr);
    const tbody = el("tbody");
    bodies.forEach((body, i) => {
      const b = body.balance;
      const tr = el("tr");
      const name = el("td", "");
      name.append(el("span", `lc-key lc-s${i % SERIES_COLORS}`), document.createTextNode(` ${b.name} (${b.currency})${b.kind === "liability" ? " · debt" : ""}`));
      tr.append(name);
      tr.append(el("td", "num", fmtNeg(body.opening_amount)));
      tr.append(el("td", "num", fmtNeg(body.closing_amount)));
      tr.append(el("td", "num " + changeClass(body), changeText(body)));
      tr.append(el("td", "num", `${fmtNeg(body.low.amount)} (${dayText(body.low.date, false)})`));
      tr.append(el("td", "num", `${fmtNeg(body.high.amount)} (${dayText(body.high.date, false)})`));
      tr.append(el("td", "num", String(body.count)));
      tbody.append(tr);
    });
    table.append(thead, tbody);
    App.labelCells(table);
    wrap.append(table);
    bodyEl.append(wrap);
  }

  function movementLegend(bodies) {
    const ul = el("ul", "lc-legend");
    bodies.forEach((body, i) => {
      const li = el("li");
      li.append(el("span", `lc-key lc-s${i % SERIES_COLORS}`), document.createTextNode(`${body.balance.name} (${body.balance.currency})`));
      ul.append(li);
    });
    return ul;
  }

  // Table view of the same points (accessible, and exact amounts).
  function movementTable(bodies) {
    const body = bodies[0];
    const one = bodies.length === 1;
    const what = body.balance.kind === "liability" ? "Debt" : "Balance";
    const det = el("details", "movement-table");
    det.append(el("summary", "", "Show as a table"));
    const wrap = el("div", "table-wrap");
    const table = el("table", "statement stack-table");
    const thead = el("thead");
    const hr = el("tr");
    const cols = [[body.interval === "day" ? "Day" : body.interval === "week" ? "Week" : "Month", ""]];
    if (one) cols.push(["In", "num"], ["Out", "num"], ["Transactions", "num"], [what, "num"]);
    else for (const b of bodies) cols.push([`${b.balance.name} (${b.balance.currency})`, "num"]);
    for (const [t, cls] of cols) hr.append(el("th", cls, t));
    thead.append(hr);
    const tbody = el("tbody");
    (body.points || []).forEach((p, i) => {
      const tr = el("tr");
      tr.append(el("td", "time", periodText(p, body.interval)));
      if (one) {
        tr.append(el("td", "num pos-text", isZero(p.money_in) ? "" : fmtAmount(p.money_in)));
        tr.append(el("td", "num neg-text", isZero(p.money_out) ? "" : fmtAmount(p.money_out)));
        tr.append(el("td", "num", p.count ? String(p.count) : ""));
        tr.append(el("td", "num", fmtNeg(p.amount)));
      } else {
        for (const b of bodies) {
          const q = (b.points || [])[i];
          tr.append(el("td", "num", q ? fmtNeg(q.amount) : ""));
        }
      }
      tbody.append(tr);
    });
    table.append(thead, tbody);
    App.labelCells(table);
    wrap.append(table);
    det.append(wrap);
    return det;
  }

  const negate = (s) => (isNeg(s) ? String(s).slice(1) : isZero(s) ? s : "-" + s);

  // About n "nice" tick values (1, 2 or 5 × 10^k apart) covering [lo, hi].
  function niceTicks(lo, hi, n) {
    if (lo === hi) {
      const pad = Math.abs(lo) / 10 || 1;
      lo -= pad;
      hi += pad;
    }
    const raw = (hi - lo) / n;
    const mag = Math.pow(10, Math.floor(Math.log10(raw)));
    const step = [1, 2, 5, 10].map((m) => m * mag).find((s) => s >= raw) || 10 * mag;
    const start = Math.floor(lo / step) * step, end = Math.ceil(hi / step) * step;
    const ticks = [];
    for (let v = start; v <= end + step / 2; v += step) ticks.push(Math.round(v / step) * step);
    return { ticks, min: start, max: end, step };
  }

  // Compact axis labels: 1,250 · 12.5K · 3.2M.
  function axisText(v, step) {
    const a = Math.abs(v);
    const fmt = (x, d) => new Intl.NumberFormat(undefined, { maximumFractionDigits: d }).format(x);
    const sign = v < 0 ? "−" : "";
    if (a >= 1e9) return sign + fmt(a / 1e9, step < 1e9 ? 2 : 0) + "B";
    if (a >= 1e6) return sign + fmt(a / 1e6, step < 1e6 ? 2 : 0) + "M";
    if (a >= 1e4) return sign + fmt(a / 1e3, step < 1e3 ? 1 : 0) + "K";
    return sign + fmt(a, step < 1 ? 2 : 0);
  }

  function svgEl(tag, attrs, text) {
    const e = document.createElementNS("http://www.w3.org/2000/svg", tag);
    for (const [k, v] of Object.entries(attrs || {})) e.setAttribute(k, String(v));
    if (text !== undefined) e.textContent = text;
    return e;
  }

  function drawMovement() {
    if (!rmData) return;
    const { bodies, box } = rmData;
    const body = bodies[0];
    const points = body.points || [];
    const many = bodies.length > 1;
    box.replaceChildren();
    const series = bodies.map((b, i) => {
      const liability = b.balance.kind === "liability";
      return {
        body: b,
        liability,
        what: liability ? "Debt" : "Balance",
        vals: (b.points || []).map((p) => Number(p.amount) || 0),
        cls: many ? ` lc-s${i % SERIES_COLORS}` : liability ? " lc-debt" : "",
      };
    });
    const W = Math.max(280, box.clientWidth || 640), H = W < 500 ? 220 : 280;
    const M = { top: 12, right: 16, bottom: 28, left: 58 };
    const iw = W - M.left - M.right, ih = H - M.top - M.bottom;
    const allVals = series.flatMap((s) => s.vals);
    let lo = Math.min(...allVals), hi = Math.max(...allVals);
    if (lo > 0 && lo > hi * 0.5) { /* keep the line readable: don't force 0 in */ } else { lo = Math.min(lo, 0); hi = Math.max(hi, 0); }
    const yt = niceTicks(lo, hi, W < 500 ? 4 : 5);
    const x = (i) => M.left + (points.length === 1 ? iw / 2 : (i / (points.length - 1)) * iw);
    const y = (v) => M.top + ih - ((v - yt.min) / (yt.max - yt.min || 1)) * ih;

    const range = `from ${points.length ? points[0].date : ""} to ${points.length ? points[points.length - 1].end_date : ""}`;
    const svg = svgEl("svg", { width: W, height: H, viewBox: `0 0 ${W} ${H}`, role: "img",
      "aria-label": many
        ? `Balances ${range}: ` + series.map((s) => `${s.body.balance.name} ${s.body.opening_amount} to ${s.body.closing_amount} ${s.body.balance.currency}`).join("; ")
        : `${series[0].what} of ${body.balance.name} ${range}: ${body.opening_amount} to ${body.closing_amount} ${body.balance.currency}` });

    // Grid and y axis.
    for (const v of yt.ticks) {
      svg.append(svgEl("line", { x1: M.left, x2: W - M.right, y1: y(v), y2: y(v), class: v === 0 ? "lc-zero" : "lc-grid" }));
      svg.append(svgEl("text", { x: M.left - 8, y: y(v), class: "lc-axis", "text-anchor": "end", "dominant-baseline": "middle" }, axisText(v, yt.step)));
    }
    // X labels: up to ~W/90 of them, evenly spread, never overlapping.
    const maxLabels = Math.max(2, Math.floor(iw / 72));
    const every = Math.max(1, Math.ceil(points.length / maxLabels));
    const label = (p) => body.interval === "month" ? `${MONTHS[Number(p.date.slice(5, 7)) - 1]} ${p.date.slice(2, 4)}` : dayText(p.date, false);
    for (let i = 0; i < points.length; i += every) {
      const anchor = points.length === 1 ? "middle" : x(i) < M.left + 24 ? "start" : x(i) > W - M.right - 24 ? "end" : "middle";
      svg.append(svgEl("text", { x: x(i), y: H - 8, class: "lc-axis", "text-anchor": anchor }, label(points[i])));
    }

    for (const s of series) {
      if (!s.vals.length) continue;
      const coords = s.vals.map((v, i) => [x(i), y(v)]);
      const line = coords.map(([px, py], i) => `${i ? "L" : "M"}${px.toFixed(1)},${py.toFixed(1)}`).join("");
      const base = y(Math.max(yt.min, Math.min(0, yt.max)));
      if (!many && coords.length > 1) {
        svg.append(svgEl("path", { d: `${line}L${coords[coords.length - 1][0].toFixed(1)},${base.toFixed(1)}L${coords[0][0].toFixed(1)},${base.toFixed(1)}Z`, class: "lc-area" + s.cls }));
      }
      svg.append(svgEl("path", { d: line, class: "lc-line" + s.cls }));
      if (coords.length === 1 || iw / (coords.length - 1) >= 14) { // markers only when they don't crowd
        for (const [px, py] of coords) svg.append(svgEl("circle", { cx: px, cy: py, r: 3, class: "lc-dot" + s.cls }));
      }
    }

    // Hover / touch: a crosshair on the nearest point and a tooltip.
    const cross = svgEl("line", { y1: M.top, y2: M.top + ih, class: "lc-cross", visibility: "hidden" });
    const focus = series.map((s) => svgEl("circle", { r: 5, class: "lc-focus" + s.cls, visibility: "hidden" }));
    const hit = svgEl("rect", { x: M.left - 6, y: M.top, width: iw + 12, height: ih, class: "lc-hit" });
    svg.append(cross, ...focus, hit);
    const tip = el("div", "lc-tip");
    tip.hidden = true;
    box.append(svg, tip);

    const show = (ev) => {
      if (!points.length) return;
      const r = svg.getBoundingClientRect();
      const px = ((ev.clientX - r.left) / r.width) * W;
      const i = points.length === 1 ? 0 : Math.max(0, Math.min(points.length - 1, Math.round(((px - M.left) / iw) * (points.length - 1))));
      const p = points[i], cx = x(i);
      let top = Infinity;
      cross.setAttribute("x1", cx); cross.setAttribute("x2", cx);
      cross.setAttribute("visibility", "visible");
      tip.replaceChildren();
      tip.append(el("div", "lc-tip-when", periodText(p, body.interval)));
      series.forEach((s, k) => {
        const q = (s.body.points || [])[i];
        if (!q) { focus[k].setAttribute("visibility", "hidden"); return; }
        const cy = y(s.vals[i]);
        top = Math.min(top, cy);
        focus[k].setAttribute("cx", cx); focus[k].setAttribute("cy", cy);
        focus[k].setAttribute("visibility", "visible");
        if (many) {
          const row = el("div", "lc-tip-amt");
          row.append(el("span", "lc-key" + s.cls), document.createTextNode(`${s.body.balance.name}: ${fmtNeg(q.amount)} ${s.body.balance.currency}`));
          tip.append(row);
        } else {
          tip.append(el("div", "lc-tip-amt", `${s.what} ${fmtNeg(q.amount)} ${s.body.balance.currency}`));
          const moves = [];
          if (!isZero(q.money_in)) moves.push(`In ${fmtAmount(q.money_in)}`);
          if (!isZero(q.money_out)) moves.push(`Out ${fmtAmount(q.money_out)}`);
          moves.push(`${q.count} transaction${q.count === 1 ? "" : "s"}`);
          tip.append(el("div", "muted", moves.join(" · ")));
        }
      });
      tip.hidden = false;
      const tw = tip.offsetWidth, scale = r.width / W;
      let left = cx * scale + 12;
      if (left + tw > r.width) left = cx * scale - tw - 12;
      tip.style.left = Math.max(0, left) + "px";
      tip.style.top = Math.max(0, top * scale - tip.offsetHeight - 8) + "px";
    };
    const hide = () => {
      tip.hidden = true;
      cross.setAttribute("visibility", "hidden");
      for (const f of focus) f.setAttribute("visibility", "hidden");
    };
    hit.addEventListener("pointermove", show);
    hit.addEventListener("pointerdown", show);
    hit.addEventListener("pointerleave", hide);
  }

  $("#rm-filter-form").addEventListener("submit", (ev) => {
    ev.preventDefault();
    const from = $("#rm-from").value, to = $("#rm-to").value;
    if (from && to && from > to) {
      statusEl.textContent = "“To” must not be earlier than “From”.";
      return;
    }
    rmQuery();
    loadBalanceMovement();
  });
  rmInterval.addEventListener("change", () => { rmQuery(); loadBalanceMovement(); });

  document.querySelectorAll("#rm-filter-form [data-preset]").forEach((btn) => {
    btn.addEventListener("click", () => {
      const { from, to } = presetRange(btn.dataset.preset);
      $("#rm-from").value = from;
      $("#rm-to").value = to;
      rmQuery();
      loadBalanceMovement();
    });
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
      bodyEl.append(el("p", "muted small report-rates", "Converted at (European Central Bank via Frankfurter): " +
        body.rates.map((r) => `1 ${r.from} = ${r.rate} ${r.to} (${r.date})`).join(" · ") + "."));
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
