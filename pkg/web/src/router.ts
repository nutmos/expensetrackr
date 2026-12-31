// Client-side router + shared helpers.
// All user data is rendered with textContent / input .value (never innerHTML).
//
// URL scheme (all served by the same index.html, see pkg/api/pages.go):
//   /, /transactions            transactions list (browse only)
//   /<res>                      balances / categories list
//   /<res>/new                  add page
//   /<res>/<uid>/edit           edit page (same form as add)
//   /balances/<uid>             a balance's transactions (balances.ts)
//   /reports, /reports/<id>     reports (reports.ts)
// Navigation between them uses history.pushState, so the browser back and
// forward buttons work and every page can be bookmarked or reloaded.
import type { ApiError, CurrencyInfo, Me, Preferences, Reply } from "./api";
import { $, $button, $form, $input, $link, errText } from "./dom";

declare global {
  interface HTMLElement {
    /** A Share button's own content and timer while it shows "Copied ✓". */
    _shareContent?: ChildNode[];
    _shareTimer?: number;
  }
}

/** What a Share button hands over (see shareText). */
export interface ShareInfo {
  summary: string;
  kind: string;
  uid: string;
  api: string;
  mcp?: string;
  url: string;
}

/** The `:name` parts of a route's path; uid is a valid, lowercase UUID. */
export type RouteParams = Partial<Record<string, string>>;

export interface RouteOptions {
  /** Selector of the .view to show. */
  view: string;
  /** The tab to mark as current. */
  section: string;
  title: string;
  enter?: (params: RouteParams, query: URLSearchParams) => unknown;
  /** The form's cancel handler: Escape and the "← List" link call it. */
  onEscape?: () => void;
}

interface Route extends RouteOptions {
  re: RegExp;
  names: string[];
}

/** YYYY-MM-DD bounds, inclusive; "" = no bound. */
export interface DateRange {
  from: string;
  to: string;
}

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

/** Class of a status line: green, red or plain. */
export type StatusKind = "ok" | "bad" | "";
/** A decimal string from the API; empty and missing ones show as "". */
type Amount = string | number | null | undefined;
type DateValue = string | Date | null | undefined;
/** The built-in fallback list has only code and name. */
type CurrencyOption = Pick<CurrencyInfo, "code" | "name"> & Partial<CurrencyInfo>;

// ---- Shared DOM helpers ----------------------------------------------------

function cell(text: string, cls?: string) {
  const td = document.createElement("td");
  td.textContent = text;
  if (cls) td.className = cls;
  return td;
}

function button(text: string, cls: string, onClick: (ev: MouseEvent) => void) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = cls;
  b.textContent = text;
  b.addEventListener("click", onClick);
  return b;
}

// An in-app link (router-handled; still a real href for new tabs).
function link(text: string, href: string, cls?: string) {
  const a = document.createElement("a");
  a.href = href;
  a.className = cls || "";
  a.textContent = text;
  return a;
}

// ---- Share (issue #247) ----------------------------------------------------
// A Share button hands a record to someone else, typically an AI agent: a
// short human summary, the record's uid and how to fetch it (REST API or
// MCP tool), and a link to its page. Phones and tablets use the system
// share sheet; elsewhere the text is copied to the clipboard. The uid is
// only put in the shared text, never rendered on the page.
function shareText({ summary, kind, uid, api, mcp, url }: ShareInfo) {
  return [
    summary,
    `${kind} uid: ${uid}`,
    `API: GET ${api}` + (mcp ? ` · MCP: ${mcp}` : ""),
    `Link: ${url}`,
  ].join("\n");
}

// Share icon (a tray with an arrow out), built with DOM calls: no innerHTML.
function shareIcon() {
  const NS = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", "share-icon");
  for (const d of ["M12 15V3", "M7 8l5-5 5 5", "M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7"]) {
    const path = document.createElementNS(NS, "path");
    path.setAttribute("d", d);
    svg.append(path);
  }
  return svg;
}

async function share(btn: HTMLElement, info: ShareInfo) {
  const text = shareText(info);
  const content = (btn._shareContent ??= [...btn.childNodes]);
  const done = (msg: string) => {
    // Icon buttons show a check mark; text buttons say "Copied ✓".
    btn.replaceChildren(btn.classList.contains("share-icon-btn") ? "✓" : msg);
    clearTimeout(btn._shareTimer);
    btn._shareTimer = setTimeout(() => btn.replaceChildren(...content), 2000);
  };
  const touch = window.matchMedia && window.matchMedia("(pointer: coarse)").matches;
  if (touch && navigator.share) {
    try {
      await navigator.share({ title: info.summary, text });
      return;
    } catch (err) {
      if (err instanceof Error && err.name === "AbortError") return; // the user closed the sheet
    }
  }
  try {
    await navigator.clipboard.writeText(text);
    done("Copied ✓");
  } catch {
    // No clipboard access (e.g. plain http on another host): let the user copy it.
    window.prompt("Copy this and paste it to your AI agent:", text);
  }
}

// A compact Share icon button for a table row; info() is called on click,
// so it reflects the current URL and data.
function shareButton(info: () => ShareInfo) {
  const b = button("", "edit share-btn share-icon-btn", (ev) => share(ev.currentTarget as HTMLElement, info()));
  b.append(shareIcon());
  b.title = "Share: copy a link and reference to this record, e.g. for an AI agent";
  b.setAttribute("aria-label", "Share");
  return b;
}

// ---- Row actions menu (issue #276) -----------------------------------------
// One "⋯" button per table row opens a small menu (Edit, Share), so a row's
// actions take one narrow column instead of three buttons that pushed past
// the card. Delete lives on the edit page only. The menu is a single
// element in <body> placed with position: fixed, so the table's scrolling
// wrapper does not clip it. Keyboard: Enter/Space/↓ open it on the first
// item, ↑/↓ move, Escape closes and returns focus, Tab closes.
let rowMenuEl: HTMLElement | null = null;
let rowMenuTrigger: HTMLElement | null = null;

function dotsIcon() {
  const NS = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", "row-menu-icon");
  for (const cx of [5, 12, 19]) {
    const c = document.createElementNS(NS, "circle");
    c.setAttribute("cx", String(cx));
    c.setAttribute("cy", "12");
    c.setAttribute("r", "1.9");
    svg.append(c);
  }
  return svg;
}

// Pencil outline for the menu's Edit item (styled like the share icon).
function pencilIcon() {
  const NS = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", "share-icon");
  const path = document.createElementNS(NS, "path");
  path.setAttribute("d", "M16.5 3.5l4 4L8 20H4v-4z");
  svg.append(path);
  return svg;
}

// Check mark for the menu's Confirm item.
function checkIcon() {
  const NS = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("class", "share-icon");
  const path = document.createElementNS(NS, "path");
  path.setAttribute("d", "M4 12.5l5.5 5.5L20 6.5");
  svg.append(path);
  return svg;
}

function closeRowMenu(focusTrigger: boolean) {
  if (!rowMenuEl || rowMenuEl.hidden) return;
  rowMenuEl.hidden = true;
  rowMenuEl.replaceChildren();
  const t = rowMenuTrigger;
  rowMenuTrigger = null;
  if (t) {
    t.setAttribute("aria-expanded", "false");
    t.closest("tr")?.classList.remove("menu-open");
    if (focusTrigger) t.focus();
  }
}

function placeRowMenu() {
  if (!rowMenuTrigger || !rowMenuEl) return;
  const r = rowMenuTrigger.getBoundingClientRect();
  const m = rowMenuEl.getBoundingClientRect();
  const gap = 4;
  // Right edges line up (the button sits at the row's end); open upward
  // when there is no room below.
  let left = Math.max(8, Math.min(r.right - m.width, window.innerWidth - m.width - 8));
  let top = r.bottom + gap;
  if (top + m.height > window.innerHeight - 8 && r.top - gap - m.height >= 8) top = r.top - gap - m.height;
  rowMenuEl.style.left = `${Math.round(left)}px`;
  rowMenuEl.style.top = `${Math.round(top)}px`;
}

function ensureRowMenu() {
  if (rowMenuEl) return rowMenuEl;
  const menu = document.createElement("div");
  rowMenuEl = menu;
  menu.className = "row-menu";
  menu.setAttribute("role", "menu");
  menu.hidden = true;
  document.body.append(menu);
  menu.addEventListener("keydown", (ev) => {
    const items = [...menu.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    const i = items.indexOf(document.activeElement as HTMLElement);
    if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
      ev.preventDefault();
      const step = ev.key === "ArrowDown" ? 1 : -1;
      items[(i + step + items.length) % items.length]?.focus();
    } else if (ev.key === "Home" || ev.key === "End") {
      ev.preventDefault();
      items[ev.key === "Home" ? 0 : items.length - 1]?.focus();
    } else if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation(); // not the page's Escape = Cancel
      closeRowMenu(true);
    } else if (ev.key === "Tab") {
      closeRowMenu(true);
    }
  });
  document.addEventListener("pointerdown", (ev) => {
    if (menu.hidden) return;
    const target = ev.target as Node;
    if (menu.contains(target) || rowMenuTrigger?.contains(target)) return;
    closeRowMenu(false);
  });
  // The menu is fixed to the viewport: on scroll it follows its button,
  // and closes once the button has left the screen.
  const follow = () => {
    if (menu.hidden || !rowMenuTrigger) return;
    const r = rowMenuTrigger.getBoundingClientRect();
    if (!rowMenuTrigger.isConnected || r.bottom < 0 || r.top > window.innerHeight) closeRowMenu(false);
    else placeRowMenu();
  };
  window.addEventListener("scroll", follow, { capture: true, passive: true });
  window.addEventListener("resize", follow);
  window.addEventListener("popstate", () => closeRowMenu(false));
  return menu;
}

function openRowMenu(trigger: HTMLElement, build: () => HTMLElement[], focusFirst: boolean) {
  const menu = ensureRowMenu();
  closeRowMenu(false);
  rowMenuTrigger = trigger;
  menu.replaceChildren(...build());
  menu.setAttribute("aria-label", trigger.getAttribute("aria-label") || "Actions");
  menu.hidden = false;
  trigger.setAttribute("aria-expanded", "true");
  trigger.closest("tr")?.classList.add("menu-open");
  placeRowMenu();
  if (focusFirst) menu.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
}

// A row's actions button. editHref: the record's edit page; shareInfo():
// what Share hands over (see share above); label: names the record for
// screen readers, e.g. "Actions for 30.00 USD, Mistake"; onConfirm: adds
// Confirm (a planned transaction).
function rowMenu({ editHref, shareInfo, label, onConfirm }: { editHref?: string; shareInfo?: () => ShareInfo; label?: string; onConfirm?: () => void }) {
  const trigger = document.createElement("button");
  trigger.type = "button";
  trigger.className = "row-menu-btn";
  trigger.setAttribute("aria-haspopup", "menu");
  trigger.setAttribute("aria-expanded", "false");
  trigger.setAttribute("aria-label", label || "Actions");
  trigger.title = onConfirm ? "Confirm, edit or share" : "Edit or share";
  trigger.append(dotsIcon());

  const build = () => {
    const items: HTMLElement[] = [];
    if (onConfirm) {
      const ok = button("", "row-menu-item", () => {
        closeRowMenu(true); // so that closing the dialog returns here too
        onConfirm();
      });
      const text = document.createElement("span");
      text.textContent = "Confirm…";
      ok.append(checkIcon(), text);
      ok.setAttribute("role", "menuitem");
      items.push(ok);
    }
    if (editHref) {
      const edit = link("", editHref, "row-menu-item");
      const text = document.createElement("span");
      text.textContent = "Edit";
      edit.append(pencilIcon(), text);
      edit.setAttribute("role", "menuitem");
      edit.addEventListener("click", () => closeRowMenu(false));
      items.push(edit);
    }
    if (shareInfo) {
      const sh = document.createElement("button");
      sh.type = "button";
      sh.className = "row-menu-item";
      sh.setAttribute("role", "menuitem");
      const text = document.createElement("span");
      text.textContent = "Share";
      sh.append(shareIcon(), text);
      sh.title = "Copy a link and reference to this record, e.g. for an AI agent";
      sh.addEventListener("click", async () => {
        await share(sh, shareInfo());
        // Leave "Copied ✓" up long enough to read, then close.
        setTimeout(() => { if (rowMenuTrigger === trigger) closeRowMenu(true); }, 900);
      });
      items.push(sh);
    }
    return items;
  };

  trigger.addEventListener("click", (ev) => {
    if (rowMenuTrigger === trigger) { closeRowMenu(false); return; }
    // detail is 0 for a keyboard "click" (Enter/Space): focus the first item.
    openRowMenu(trigger, build, ev.detail === 0);
  });
  trigger.addEventListener("keydown", (ev) => {
    if (ev.key === "ArrowDown" && rowMenuTrigger !== trigger) {
      ev.preventDefault();
      openRowMenu(trigger, build, true);
    } else if (ev.key === "Escape" && rowMenuTrigger === trigger) {
      ev.preventDefault();
      ev.stopPropagation();
      closeRowMenu(true);
    }
  });
  return trigger;
}

function clearErrors(form: HTMLElement) {
  form.querySelectorAll(".err").forEach((el) => (el.textContent = ""));
  form.querySelectorAll("input, select").forEach((el) => el.classList.remove("invalid"));
}

// Keep unfamiliar API messages intact so specific validation details survive.
function fieldErrorText(name: string, message: string): string {
  const field = name.replace(/^splits\[\d+\]\./, "");
  if (field === "to_balance_uid" && message === "must differ from balance_uid") {
    return "Choose a different account";
  }
  if (message === "is required" || message.startsWith("is required for ")) {
    switch (field) {
      case "balance_uid": return "Choose an account";
      case "to_balance_uid": return "Choose a destination account";
      case "category_uid": return "Choose a category";
      case "amount": return "Enter an amount";
    }
  }
  return message;
}

// Field errors from a 422 body next to the matching inputs (by name).
function showFieldErrors(form: HTMLElement, fields: Record<string, string> | undefined) {
  for (const [name, msg] of Object.entries(fields || {})) {
    const errEl = form.querySelector(`.err[data-for="${CSS.escape(name)}"]`);
    if (errEl) errEl.textContent = fieldErrorText(name, msg);
    const input = form.querySelector(`[name="${CSS.escape(name)}"]`);
    if (input) input.classList.add("invalid");
  }
}

function setStatus(el: HTMLElement, text: string, kind?: StatusKind) {
  el.textContent = text;
  el.className = kind || "";
}

// Optimistic locking: a record's ETag value for If-Match.
function ifMatch(version: number) { return { "If-Match": `"${version}"` }; }

// Show a version-conflict box (409 version_conflict) with a reload button.
function showConflict(box: HTMLElement, text: string, onReload: () => void) {
  $(".conflict-msg", box).textContent = text;
  $(".conflict-reload", box).onclick = onReload;
  box.hidden = false;
}
function hideConflict(box: HTMLElement) { box.hidden = true; }

// ---- Flash messages (shown once on the next list render) -------------------

let flash: { list: string; text: string; uid?: string; more?: HTMLAnchorElement } | null = null;

// more: a link shown after the text.
function setFlash(list: string, text: string, uid?: string, more?: HTMLAnchorElement) { flash = { list, text, uid, more }; }

// Show (and consume) the flash for list `name` (or any of an array of
// names) in #flash-<target> (default: #flash-<name>); returns the uid to
// highlight.
function takeFlash(name: string | string[], target?: string): string | null {
  const names = Array.isArray(name) ? name : [name];
  const el = document.querySelector<HTMLElement>(`#flash-${target || names[0]}`);
  if (!flash || !names.includes(flash.list)) {
    if (el) el.hidden = true;
    return null;
  }
  const f = flash;
  flash = null;
  if (el) {
    el.textContent = f.text;
    if (f.more) el.append(" ", f.more);
    el.className = "flash";
    el.hidden = false;
  }
  return f.uid || null;
}

// ---- Router ----------------------------------------------------------------

const routes: Route[] = [];

// route("/balances/:uid/edit", {view, section, title, enter(params, query)})
function route(pattern: string, opts: RouteOptions) {
  const names: string[] = [];
  const re = new RegExp("^" + pattern.replace(/:([a-z]+)/g, (_, n) => { names.push(n); return "([^/]+)"; }) + "/?$");
  routes.push({ re, names, ...opts });
}

let current: { route: Route; path: string; url: string } | null = null;

function currentURL() { return location.pathname + location.search; }

function match(pathname: string) {
  for (const r of routes) {
    const m = r.re.exec(pathname);
    if (!m) continue;
    const params: RouteParams = {};
    r.names.forEach((n, i) => (params[n] = decodeURIComponent(m[i + 1])));
    if (params.uid !== undefined) {
      params.uid = params.uid.toLowerCase();
      if (!UUID_RE.test(params.uid)) return null;
    }
    return { r, params };
  }
  return null;
}

// The narrow-screen layout; the same width as in style.css.
const phoneLayout = matchMedia("(max-width: 640px)");

// Marks the open section's tab. On phones the bar has no Categories tab: they
// are under Settings, which is lit there (style.css), so say so to screen
// readers too.
function markTab(section: string) {
  for (const s of ["transactions", "balances", "categories", "reports", "settings"]) {
    const tab = $(`#tab-${s}`);
    tab.classList.toggle("active", s === section);
    if (s === section) tab.setAttribute("aria-current", "page"); else tab.removeAttribute("aria-current");
  }
  if (section === "categories" && phoneLayout.matches) $("#tab-settings").setAttribute("aria-current", "true");
}
phoneLayout.addEventListener("change", () => markTab(current ? current.route.section : ""));

function render() {
  if (!signedIn) return;
  let path = location.pathname;
  if (path === "/login" || path === "/register") {
    history.replaceState(null, "", nextParam() || "/transactions");
    path = location.pathname;
  }
  // Old hash links (/#balances) from before real paths: map them once.
  const legacy: Partial<Record<string, string>> = { "#transactions": "/transactions", "#balances": "/balances", "#categories": "/categories" };
  const legacyPath = legacy[location.hash];
  if (path === "/" && legacyPath) {
    history.replaceState(history.state, "", legacyPath);
    path = location.pathname;
  }
  if (path === "/") path = "/transactions";
  const m = match(path);
  document.querySelectorAll<HTMLElement>(".view").forEach((v) => (v.hidden = true));
  const section = m ? m.r.section : "";
  markTab(section);
  if (!m) {
    $("#view-notfound").hidden = false;
    document.title = "Not found · Expense Log";
    current = null;
    return;
  }
  $(m.r.view).hidden = false;
  document.title = (m.r.title ? m.r.title + " · " : "") + "Expense Log";
  current = { route: m.r, path, url: currentURL() };
  window.scrollTo(0, 0);
  Promise.resolve(m.r.enter && m.r.enter(m.params, new URLSearchParams(location.search)))
    .catch((err) => console.error(err));
}

// Go to an in-app URL, adding a history entry (or replacing the current one).
// The new entry remembers where we came from so "Save"/"Cancel" can go back.
function navigate(url: string, { replace = false } = {}) {
  const state = { from: replace ? (history.state && history.state.from) || null : currentURL() };
  if (replace) history.replaceState(state, "", url);
  else history.pushState(state, "", url);
  render();
}

// Leave a form page for its list. When we got here from that list in this
// tab (the usual case), step back in history so the list keeps its filters
// and the add/edit page does not linger in the back stack; otherwise (page
// opened directly) replace this entry with the list. `alsoFrom` (a RegExp
// of paths) names other pages to step back to the same way, e.g. a
// balance's transactions page for the transaction form.
function returnToList(listPath: string, alsoFrom?: RegExp) {
  const from = history.state && history.state.from;
  if (from) {
    const fromPath = new URL(from, location.origin).pathname;
    if (fromPath === listPath || (listPath === "/transactions" && fromPath === "/") || (alsoFrom && alsoFrom.test(fromPath))) {
      history.back();
      return;
    }
  }
  navigate(listPath, { replace: true });
}

// Remember the current list URL (incl. filters) without a new history entry.
function replaceQuery(search: string) {
  history.replaceState(history.state, "", location.pathname + (search ? "?" + search : ""));
  if (current) current.url = currentURL();
}

// Intercept clicks on same-origin links that the router knows.
document.addEventListener("click", (ev) => {
  if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  const a = (ev.target as Element).closest<HTMLAnchorElement>("a[href]");
  if (!a || a.target || a.hasAttribute("download")) return;
  // "← List" on a form page behaves like Cancel (keeps the list's filters).
  if (a.classList.contains("back-link") && current && current.route.onEscape) {
    ev.preventDefault();
    current.route.onEscape();
    return;
  }
  const u = new URL(a.href, location.href);
  if (u.origin !== location.origin || u.pathname.startsWith("/api/") || u.pathname.startsWith("/static/")) return;
  if (u.pathname !== "/" && !match(u.pathname)) return;
  ev.preventDefault();
  if (u.pathname + u.search === currentURL()) { render(); return; }
  navigate(u.pathname + u.search);
});

window.addEventListener("popstate", () => { if (signedIn) render(); else showAuth(); });

// Escape on a form page = Cancel (onEscape is the form's cancel handler).
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || !current || !current.route.onEscape) return;
  // Escape in an open dialog (e.g. Delete balance) only closes the dialog.
  if (document.querySelector("dialog[open]")) return;
  current.route.onEscape();
});

// ---- Currencies (issue #25) -------------------------------------------
// The list comes from GET /api/currencies (pkg/money is the source of
// truth). Fetched once; a small built-in list is used if it can't load.
const FALLBACK_CURRENCIES: CurrencyOption[] = ["AUD", "EUR", "GBP", "JPY", "MYR", "SGD", "THB", "USD"].map((code) => ({ code, name: "" }));
let currenciesP: Promise<CurrencyOption[]> | null = null;
// Display-only flag emoji per code (the API's "flag"); never submitted.
const currencyFlags = new Map<string, string>();
function loadCurrencies(): Promise<CurrencyOption[]> {
  if (!currenciesP) {
    currenciesP = fetch("/api/currencies")
      .then((r) => (r.ok ? r.json() : Promise.reject()))
      .then((b: { currencies?: CurrencyInfo[] }): CurrencyOption[] => (b.currencies && b.currencies.length ? b.currencies : FALLBACK_CURRENCIES))
      .catch(() => { currenciesP = null; return FALLBACK_CURRENCIES; })
      .then((list) => { for (const c of list) if (c.flag) currencyFlags.set(c.code, c.flag); return list; });
  }
  return currenciesP;
}
// "🇹🇭 THB" for display (just "THB" if the flag is unknown or not loaded);
// a no-break space keeps the flag on the same line as its code.
function currencyText(code: string) {
  const f = currencyFlags.get(code);
  return f ? `${f}\u00a0${code}` : code || "";
}
// Select `code` in a currency <select>, adding an option if it is unknown
// (so a stored value is never silently dropped).
function setCurrency(sel: HTMLSelectElement, code: string | null | undefined) {
  code = (code || "").toUpperCase();
  if (code && ![...sel.options].some((o) => o.value === code)) {
    sel.append(Object.assign(document.createElement("option"), { value: code, textContent: currencyText(code) }));
  }
  sel.value = code;
}
// The signed-in user's preferences (preferences in GET /api/auth/me).
// Read on every call, so a change in Settings applies at once; {} if they
// can't be read.
async function loadPreferences(): Promise<Partial<Preferences>> {
  try {
    const res = await fetch("/api/auth/me");
    if (!res.ok) return {};
    const me: Me = await res.json();
    return me.preferences || {};
  } catch (_) { return {}; }
}
// The codes a "mine" currency picker offers: the user's currencies plus
// the base currency, or null (every currency) when none are chosen.
function myCurrencyCodes(prefs: Partial<Preferences> | null) {
  const list = (prefs && prefs.currencies) || [];
  if (!list.length) return null;
  return new Set(prefs?.base_currency ? [...list, prefs.base_currency] : list);
}
// Fill a currency <select> with "🇹🇭 THB · Baht" style options (value =
// plain code; the flag is only in the label, so search by code/name works).
// With { mine: true } only the currencies chosen in Settings (and the base
// currency) are offered, when the user chose any; the value already
// selected is always kept, so editing an older record never loses it.
async function fillCurrencySelect(sel: HTMLSelectElement, opts: { mine?: boolean } = {}) {
  const [all, prefs] = await Promise.all([loadCurrencies(), opts.mine ? loadPreferences() : null]);
  const mine = myCurrencyCodes(prefs);
  const list = mine ? all.filter((c) => mine.has(c.code)) : all;
  const keep = sel.value;
  sel.replaceChildren(Object.assign(document.createElement("option"), { value: "", textContent: "Select a currency…" }));
  for (const c of list) {
    sel.append(Object.assign(document.createElement("option"), { value: c.code, textContent: c.name ? `${currencyText(c.code)} · ${c.name}` : currencyText(c.code) }));
  }
  setCurrency(sel, keep);
}

// "3361.50" -> "3,361.50" in the viewer's locale (display only; keeps the
// API's digits and scale). Signs (-, +, −) are kept. Empty stays empty.
function fmtAmount(v: Amount) {
  const s = String(v ?? "").trim();
  if (!s) return s;
  const m = /^([+\-\u2212]?)(\d+(?:\.\d+)?)$/.exec(s);
  if (!m) return s;
  const scale = (m[2].split(".")[1] || "").length;
  const opts = { minimumFractionDigits: scale, maximumFractionDigits: scale };
  try { return m[1] + new Intl.NumberFormat(undefined, opts).format(m[2] as `${number}`); } catch (_) { return s; }
}

// Whether an exact decimal string is zero ("0", "0.00", "-0.00"); empty counts as zero.
const isZero = (v: Amount) => !/[1-9]/.test(String(v ?? ""));

// A balance amount for display (issue #188): "-1234.50" -> "(1,234.50)",
// accounting style; a non-negative amount is fmtAmount. Colour is up to the
// caller (assets plain, liability debts in .debt-text).
function fmtBalance(v: Amount) {
  const s = String(v ?? "").trim();
  const m = /^[-\u2212](\d+(?:\.\d+)?)$/.exec(s);
  if (!m) return fmtAmount(s);
  return /^0*\.?0*$/.test(m[1]) ? fmtAmount(m[1]) : `(${fmtAmount(m[1])})`;
}

// "06 Oct 2026 21:06" (DD MMM YYYY HH:mm), or "06 Oct 2026 9:06 PM" when the
// device uses a 12-hour clock, in the device's time zone, for any value Date
// accepts (RFC 3339 string, Date). The raw value if unparsable (issue #163:
// one friendly date-time format across the web UI; issue #234: the time
// follows the device's 12/24-hour preference).
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const toDate = (v: DateValue) => {
  if (v === null || v === undefined || v === "") return null;
  const d = v instanceof Date ? v : new Date(v);
  return isNaN(d.getTime()) ? undefined : d;
};
const p2 = (n: number) => String(n).padStart(2, "0");

// True when the device prefers a 12-hour clock. Browsers expose the OS
// setting through the default locale's hour cycle (h11/h12 = 12-hour);
// falls back to checking for a day-period ("AM"/"PM") in a formatted time.
let hour12Cache: boolean | null = null;
function uses12Hour(): boolean {
  if (hour12Cache !== null) return hour12Cache;
  hour12Cache = false;
  try {
    const f = new Intl.DateTimeFormat(undefined, { hour: "numeric" });
    const o = f.resolvedOptions();
    if (o.hourCycle) hour12Cache = o.hourCycle === "h11" || o.hourCycle === "h12";
    else if (typeof o.hour12 === "boolean") hour12Cache = o.hour12;
    else hour12Cache = f.formatToParts(new Date(2000, 0, 1, 13)).some((p) => p.type === "dayPeriod");
  } catch (_) { /* old browser: keep 24-hour */ }
  return hour12Cache;
}

// "06 Oct 2026" (DD MMM YYYY) in the device's time zone.
function fmtDate(v: DateValue) {
  const d = toDate(v);
  if (d === null) return "";
  if (d === undefined) return String(v);
  return `${p2(d.getDate())} ${MONTHS[d.getMonth()]} ${d.getFullYear()}`;
}

// "06 Oct 2026", or "06 Oct", from a calendar day "2026-10-06" (no time zone
// shift).
function fmtDay(day: string, withYear = true) {
  const [y, m, d] = day.split("-").map(Number);
  return `${p2(d)} ${MONTHS[m - 1]}${withYear ? ` ${y}` : ""}`;
}

// The time of day: "21:06" on a 24-hour device, "9:06 PM" on a 12-hour one.
// Also accepts a bare "HH:MM" string (a time input's value).
function fmtTime(v: DateValue) {
  let h: number, m: number;
  const hm = typeof v === "string" ? /^(\d{2}):(\d{2})(?::\d{2}(?:\.\d+)?)?$/.exec(v) : null;
  if (hm) {
    h = Number(hm[1]); m = Number(hm[2]);
  } else {
    const d = toDate(v);
    if (d === null) return "";
    if (d === undefined) return String(v);
    h = d.getHours(); m = d.getMinutes();
  }
  if (!uses12Hour()) return `${p2(h)}:${p2(m)}`;
  return `${h % 12 || 12}:${p2(m)} ${h < 12 ? "AM" : "PM"}`;
}

function fmtDateTime(v: DateValue) {
  const d = toDate(v);
  if (d === null) return "";
  if (d === undefined) return String(v);
  return `${fmtDate(d)} ${fmtTime(d)}`;
}

// Copies each column header's text onto the row's cells as data-label, so
// the narrow-screen card layout (.stack-table in style.css) can show
// "Label  value" lines (issue #171). Call after the rows are rendered.
function labelCells(table: HTMLTableElement) {
  const head = [...table.querySelectorAll("thead th")].map((th) => (th.textContent ?? "").trim());
  for (const tr of table.querySelectorAll<HTMLTableRowElement>("tbody tr, tfoot tr")) {
    [...tr.cells].forEach((td, i) => { if (head[i]) td.dataset.label = head[i]; });
  }
}

// setDateRange adds a whole-day date filter (inclusive YYYY-MM-DD bounds,
// either may be empty) to params, read in this device's time zone: the
// dates go as is with tz=<IANA zone>. If the browser can't name its zone,
// the bounds are sent as RFC 3339 instants with the device's offset.
function setDateRange(params: URLSearchParams, from: string, to: string) {
  let tz = "";
  try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch (_) { /* old browser */ }
  if (tz) {
    if (from) params.set("from", from);
    if (to) params.set("to", to);
    if (from || to) params.set("tz", tz);
    return;
  }
  const p2 = (n: number) => String(n).padStart(2, "0");
  const stamp = (s: string, h: number, mi: number, sec: number) => {
    const [y, m, d] = s.split("-").map(Number);
    const t = new Date(y, m - 1, d, h, mi, sec);
    const off = -t.getTimezoneOffset();
    return `${s}T${p2(h)}:${p2(mi)}:${p2(sec)}${off >= 0 ? "+" : "-"}${p2(Math.floor(Math.abs(off) / 60))}:${p2(Math.abs(off) % 60)}`;
  };
  if (from) params.set("from", stamp(from, 0, 0, 0));
  if (to) params.set("to", stamp(to, 23, 59, 59));
}

// ---- Default date filter (issue #183) ------------------------------------
// Transaction lists (/transactions and /balances/<uid>) open on the current
// month. When the user applies a date filter (including Clear = all time),
// that choice is remembered for 24 hours in this browser and used by every
// transaction list whose URL names no range. A range in the URL always wins.
const DATE_FILTER_KEY = "expensetrackr.dateFilter";
const DATE_FILTER_TTL = 24 * 60 * 60 * 1000;
const YMD_RE = /^\d{4}-\d{2}-\d{2}$/;
const ymdOrEmpty = (v: string | null | undefined) => (v && YMD_RE.test(v) ? v : "");

// First and last day of this month in the device's time zone.
function currentMonthRange(now = new Date()): DateRange {
  const p2 = (n: number) => String(n).padStart(2, "0");
  const y = now.getFullYear(), m = now.getMonth();
  const last = new Date(y, m + 1, 0).getDate();
  return { from: `${y}-${p2(m + 1)}-01`, to: `${y}-${p2(m + 1)}-${p2(last)}` };
}

function cachedDateFilter(): DateRange | null {
  try {
    const v = JSON.parse(localStorage.getItem(DATE_FILTER_KEY) || "null");
    if (!v || typeof v.at !== "number" || Date.now() - v.at > DATE_FILTER_TTL || v.at > Date.now()) return null;
    return { from: ymdOrEmpty(v.from), to: ymdOrEmpty(v.to) };
  } catch (_) { return null; }
}

// The date range a transaction list should show for this URL query:
// the URL's own range, else the remembered choice, else this month.
function dateFilter(query?: URLSearchParams): DateRange {
  if (query && (query.has("from") || query.has("to"))) {
    return { from: ymdOrEmpty(query.get("from")), to: ymdOrEmpty(query.get("to")) };
  }
  return cachedDateFilter() || currentMonthRange();
}

// Remember a date range the user applied (empty strings = no bound).
function rememberDateFilter(from: string, to: string) {
  try {
    localStorage.setItem(DATE_FILTER_KEY, JSON.stringify({ from: ymdOrEmpty(from), to: ymdOrEmpty(to), at: Date.now() }));
  } catch (_) { /* storage unavailable: the URL still carries the range */ }
}

export const App = {
  dateFilter, rememberDateFilter, currentMonthRange,
  setDateRange, labelCells, loadCurrencies, loadPreferences, currencyText, setCurrency, fillCurrencySelect, fmtAmount, isZero, fmtBalance, fmtDateTime, fmtDate, fmtDay, fmtTime, uses12Hour,
  cell, button, link, share, shareText, shareButton, rowMenu, clearErrors, showFieldErrors, setStatus,
  setFlash, takeFlash, route, navigate, returnToList, replaceQuery, ifMatch, showConflict, hideConflict,
  isUUID: (s: string) => UUID_RE.test(s),
  // Paths of a balance's transactions page (/balances/<uid>).
  BALANCE_PAGE_RE: /^\/balances\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i,
};

// ---- Authentication (issues #30, #32) -----------------------------------
// Signed-out visitors always get the Log in page (/login). A separate
// Create account page (/register) is reachable from it only while
// registration is open, i.e. on first run when no account exists yet (the
// server answers GET /api/auth/me with 401 code setup_required). Creating
// the account does not sign in: the user then logs in on /login. Deep links
// go to /login?next=<original URL> and return there after logging in.
// Only the display name / username is shown, never uids.

let signedIn = false;
let setupMode = false;        // current page is Create account
let registrationOpen = false; // from setup_required

// Only same-site app paths are valid return targets.
function safeNext(n: string | null) {
  if (!n || n[0] !== "/" || n.startsWith("//") || n.startsWith("/\\")) return "";
  const p = new URL(n, location.origin).pathname;
  if (p === "/login" || p === "/register" || p.startsWith("/api/") || p.startsWith("/static/")) return "";
  return n;
}
function nextParam() { return safeNext(new URLSearchParams(location.search).get("next")); }
function authURL(path: string, next: string) { return path + (next ? "?next=" + encodeURIComponent(next) : ""); }

function showApp(user: Pick<Me, "display_name" | "username">) {
  signedIn = true;
  $("#view-login").hidden = true;
  $("#app-nav").hidden = false;
  $("#user-name").textContent = user.display_name || user.username || "";
  $("#user-bar").hidden = false;
  const p = location.pathname;
  if (p === "/login" || p === "/register") history.replaceState(null, "", nextParam() || "/transactions");
  render();
}

// Show the signed-out page for the current URL. Anything other than
// /login or /register becomes /login?next=<that URL>.
function showAuth(notice?: string) {
  signedIn = false;
  let p = location.pathname;
  if (p !== "/login" && p !== "/register") {
    const next = safeNext(currentURL());
    history.replaceState(null, "", authURL("/login", next && next !== "/" ? next : ""));
    p = "/login";
  }
  if (p === "/register" && !registrationOpen) {
    history.replaceState(null, "", authURL("/login", nextParam()));
    p = "/login";
    notice = notice || "Registration is closed. Ask an existing user to create an account for you.";
  }
  const setup = p === "/register";
  setupMode = setup;
  document.querySelectorAll<HTMLElement>(".view").forEach((v) => (v.hidden = true));
  $("#app-nav").hidden = true;
  $("#user-bar").hidden = true;
  $("#user-name").textContent = "";
  $("#login-title").textContent = setup ? "Create account" : "Log in";
  // Rules only matter when choosing credentials (#150).
  $button("#username-info").hidden = !setup;
  setUsernameHint(false);
  $("#password-rules").hidden = !setup;
  const nt = $("#login-notice");
  nt.textContent = notice || "";
  nt.hidden = !notice;
  $("#login-display-row").hidden = !setup;
  $input("#login-password").autocomplete = setup ? "new-password" : "current-password";
  $button("#login-submit").textContent = setup ? "Create account" : "Log in";
  // Switch button: login -> Create account only while registration is open;
  // register -> back to Log in always.
  const sw = $("#auth-switch"), swb = $link("#auth-switch-btn");
  if (setup) {
    $("#auth-switch-hint").textContent = "Already have an account?";
    swb.textContent = "Back to log in";
    swb.href = authURL("/login", nextParam());
    sw.hidden = false;
  } else {
    $("#auth-switch-hint").textContent = "No account yet — create one to get started.";
    swb.textContent = "Create account";
    swb.href = authURL("/register", nextParam());
    sw.hidden = !registrationOpen;
  }
  $("#login-error").hidden = true;
  $input("#login-password").value = "";
  clearErrors($form("#login-form"));
  updatePasswordRules(false);
  document.title = (setup ? "Create account" : "Log in") + " · Expense Log";
  $("#view-login").hidden = false;
  $input("#login-username").focus();
}

// ---- Create account: username (i) hint and password checklist (#150) ----
// Mirrors pkg/auth.CheckPasswordRules: 8..72 bytes (bcrypt's limit), so the
// length is measured in UTF-8 bytes like the server does.
const PASSWORD_RULES = {
  min: (n: number) => n >= 8,
  max: (n: number) => n <= 72,
};
const utf8 = new TextEncoder();

function setUsernameHint(open: boolean) {
  $button("#username-info").setAttribute("aria-expanded", open ? "true" : "false");
  $("#username-hint").hidden = !open;
}
$button("#username-info").addEventListener("click", () => {
  setUsernameHint(!!$("#username-hint").hidden);
});

// Marks each rule met / not met for the current password and returns whether
// all are met. While the box is empty the rules stay neutral; an unmet rule
// only turns red once it can no longer be fixed by typing more (max), or
// when strict (on submit).
function updatePasswordRules(strict: boolean) {
  const pw = $input("#login-password").value;
  const n = utf8.encode(pw).length;
  let ok = true;
  $("#password-rules").querySelectorAll<HTMLElement>("li[data-rule]").forEach((li) => {
    const met = PASSWORD_RULES[li.dataset.rule as keyof typeof PASSWORD_RULES](n);
    ok = ok && met;
    const bad = !met && (strict || (pw !== "" && li.dataset.rule === "max"));
    li.classList.toggle("met", pw !== "" && met);
    li.classList.toggle("unmet", bad);
  });
  return ok;
}
$input("#login-password").addEventListener("input", () => {
  if (setupMode) updatePasswordRules(false);
});

function showLogin(setup: boolean) { registrationOpen = setup; showAuth(); }

// Switching between Log in and Create account (no full reload).
$link("#auth-switch-btn").addEventListener("click", (ev) => {
  if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
  ev.preventDefault();
  ev.stopPropagation();
  history.pushState(null, "", (ev.currentTarget as HTMLAnchorElement).getAttribute("href"));
  showAuth();
});

// Any API 401 (expired / revoked session) drops back to the login view.
const origFetch = window.fetch.bind(window);
window.fetch = async (input, init) => {
  const res = await origFetch(input, init);
  const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
  if (res.status === 401 && signedIn && url.startsWith("/api/") && !url.startsWith("/api/auth/")) {
    res.clone().json().then((b: Partial<ApiError> | null) => showLogin(b?.code === "setup_required"), () => showLogin(false));
  }
  return res;
};

$form("#login-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const form = ev.target as HTMLFormElement;
  clearErrors(form);
  const err = $("#login-error");
  err.hidden = true;
  if (setupMode && !updatePasswordRules(true)) {
    $input("#login-password").classList.add("invalid");
    $input("#login-password").focus();
    return;
  }
  const body: { username: string; password: string; display_name?: string } = { username: $input("#login-username").value.trim(), password: $input("#login-password").value };
  if (setupMode && $input("#login-display").value.trim()) body.display_name = $input("#login-display").value.trim();
  const btn = $button("#login-submit");
  btn.disabled = true;
  try {
    const res = await origFetch(setupMode ? "/api/auth/register" : "/api/auth/login", {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
    });
    const data: Reply<Pick<Me, "display_name" | "username">> = await res.json().catch(() => ({}));
    if (res.ok) {
      $input("#login-password").value = "";
      if (setupMode) {
        // Creating an account does not log in (#165): go to Log in with the
        // new username filled in, and let the user sign in themselves.
        // Registration is closed now that an account exists.
        registrationOpen = false;
        history.replaceState(null, "", authURL("/login", nextParam()));
        showAuth("Account created. Log in with your new username and password.");
        $input("#login-username").value = data.username || body.username;
        $input("#login-display").value = "";
        $input("#login-password").focus();
        return;
      }
      showApp(data);
      return;
    }
    if (res.status === 422) showFieldErrors(form, data.fields);
    if (res.status === 403 && data.code === "registration_closed") {
      registrationOpen = false;
      history.replaceState(null, "", authURL("/login", nextParam()));
      showAuth("Registration is closed. Ask an existing user to create an account for you.");
      return;
    }
    err.textContent = data.error === "validation failed" ? "Please fix the fields above." : (data.error || "Something went wrong.");
    err.hidden = false;
    $input("#login-password").value = "";
    updatePasswordRules(false);
    $input("#login-password").focus();
  } catch (e) {
    err.textContent = "Network error: " + errText(e);
    err.hidden = false;
  } finally {
    btn.disabled = false;
  }
});

$button("#logout-btn").addEventListener("click", async () => {
  await origFetch("/api/auth/logout", { method: "POST" }).catch(() => {});
  registrationOpen = false;
  history.pushState(null, "", "/login");
  showAuth();
});

async function boot() {
  try {
    const res = await origFetch("/api/auth/me");
    if (res.ok) { showApp(await res.json() as Me); return; }
    const b: Partial<ApiError> = await res.json().catch(() => ({}));
    showLogin(b.code === "setup_required");
  } catch (e) {
    showLogin(false);
  }
}

// Signed amount fields (issue #196): inputmode="decimal" gives phones a
// keypad with no minus key (notably iOS), so inputs marked data-signed get a
// "±" button that flips the leading "-". It fires "input" so live previews
// (e.g. the asset sale total) update as if typed.
function addSignToggles() {
  document.querySelectorAll<HTMLInputElement>("input[data-signed]").forEach((input) => {
    const row = document.createElement("span");
    row.className = "signed-row";
    input.before(row);
    row.appendChild(input);
    const b = button("±", "secondary sign-toggle", () => {
      const v = input.value.trim();
      input.value = v.startsWith("-") ? v.slice(1) : "-" + v;
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.focus();
    });
    b.setAttribute("aria-label", "Toggle negative");
    b.title = "Make negative / positive";
    row.appendChild(b);
  });
}

// Start once every script has registered its routes.
document.addEventListener("DOMContentLoaded", addSignToggles);
document.addEventListener("DOMContentLoaded", boot);
