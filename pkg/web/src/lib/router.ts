// Client-side router. URL scheme (all served by the same index.html, see
// pkg/api/pages.go):
//   /, /transactions            transactions list (browse only)
//   /<res>                      balances / categories list
//   /<res>/new                  add page
//   /<res>/<uid>/edit           edit page (same form as add)
//   /balances/<uid>             a balance's transactions (pages/balances)
//   /reports, /reports/<id>     reports (pages/reports)
// Navigation between them uses history.pushState, so the browser back and
// forward buttons work and every page can be bookmarked or reloaded.
import { $, isPlainClick } from "./dom";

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
  pattern: RegExp;
  names: string[];
}

const UUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";
const UUID_RE = new RegExp(`^${UUID}$`);
export const isUUID = (text: string): boolean => UUID_RE.test(text);
/** Paths of a balance's transactions page (/balances/<uid>). */
export const BALANCE_PAGE_RE = new RegExp(`^/balances/${UUID}$`, "i");

const routes: Route[] = [];
let current: Route | null = null;
let running = false; // only while signed in (auth.ts)

/** route("/balances/:uid/edit", { view, section, title, enter(params, query) }) */
export function route(path: string, options: RouteOptions): void {
  const names: string[] = [];
  const pattern = new RegExp("^" + path.replace(/:([a-z]+)/g, (_, name) => { names.push(name); return "([^/]+)"; }) + "/?$");
  routes.push({ pattern, names, ...options });
}

export const currentURL = (): string => location.pathname + location.search;

function match(pathname: string) {
  for (const candidate of routes) {
    const found = candidate.pattern.exec(pathname);
    if (!found) continue;
    const params: RouteParams = {};
    candidate.names.forEach((name, i) => (params[name] = decodeURIComponent(found[i + 1])));
    if (params.uid !== undefined) {
      params.uid = params.uid.toLowerCase();
      if (!isUUID(params.uid)) return null;
    }
    return { route: candidate, params };
  }
  return null;
}

// The narrow-screen layout; the same width as in style.css.
const phoneLayout = matchMedia("(max-width: 640px)");

// Marks the open section's tab. On phones the bar has no Categories tab: they
// are under Settings, which is lit there (style.css), so say so to screen
// readers too.
function markTab(section: string) {
  for (const name of ["transactions", "balances", "categories", "reports", "settings"]) {
    markCurrent($(`#tab-${name}`), name === section);
  }
  if (section === "categories" && phoneLayout.matches) $("#tab-settings").setAttribute("aria-current", "true");
}
phoneLayout.addEventListener("change", () => markTab(current ? current.section : ""));

/** Marks a tab or link as the open page's, or not. */
export function markCurrent(tab: HTMLElement, isCurrent: boolean): void {
  tab.classList.toggle("active", isCurrent);
  if (isCurrent) tab.setAttribute("aria-current", "page"); else tab.removeAttribute("aria-current");
}

/** Hides every page; the caller shows the one it wants. */
export function hideViews(): void {
  document.querySelectorAll<HTMLElement>(".view").forEach((view) => (view.hidden = true));
}

export function setTitle(title: string): void {
  document.title = (title ? title + " · " : "") + "Expense Log";
}

// Old hash links (/#balances) from before real paths.
const LEGACY_PATHS: Partial<Record<string, string>> = { "#transactions": "/transactions", "#balances": "/balances", "#categories": "/categories" };

function render() {
  if (!running) return;
  const legacyPath = LEGACY_PATHS[location.hash];
  if (location.pathname === "/" && legacyPath) history.replaceState(history.state, "", legacyPath);
  const path = location.pathname === "/" ? "/transactions" : location.pathname;
  const matched = match(path);
  hideViews();
  current = matched && matched.route;
  markTab(current ? current.section : "");
  if (!matched) {
    $("#view-notfound").hidden = false;
    setTitle("Not found");
    return;
  }
  const { route: { view, title, enter }, params } = matched;
  $(view).hidden = false;
  setTitle(title);
  window.scrollTo(0, 0);
  Promise.resolve(enter && enter(params, new URLSearchParams(location.search)))
    .catch((err) => console.error(err));
}

/** Shows the page of the URL, and from now on follows it. */
export function startRouter(): void {
  running = true;
  render();
}
/** Signed out: the URL is auth.ts's business. */
export function stopRouter(): void { running = false; }

/**
 * Goes to an in-app URL, adding a history entry (or replacing the current
 * one). The new entry remembers where we came from so "Save"/"Cancel" can go
 * back.
 */
export function navigate(url: string, { replace = false } = {}): void {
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
export function returnToList(listPath: string, alsoFrom?: RegExp): void {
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

/** Remembers the current list URL (incl. filters) without a new history entry. */
export function replaceQuery(params: URLSearchParams): void {
  const search = params.toString();
  history.replaceState(history.state, "", location.pathname + (search ? "?" + search : ""));
}

// Intercept clicks on same-origin links that the router knows.
document.addEventListener("click", (ev) => {
  if (ev.defaultPrevented || !isPlainClick(ev)) return;
  const anchor = (ev.target as Element).closest<HTMLAnchorElement>("a[href]");
  if (!anchor || anchor.target || anchor.hasAttribute("download")) return;
  // "← List" on a form page behaves like Cancel (keeps the list's filters).
  if (anchor.classList.contains("back-link") && current?.onEscape) {
    ev.preventDefault();
    current.onEscape();
    return;
  }
  const target = new URL(anchor.href, location.href);
  if (target.origin !== location.origin || target.pathname.startsWith("/api/") || target.pathname.startsWith("/static/")) return;
  if (target.pathname !== "/" && !match(target.pathname)) return;
  ev.preventDefault();
  if (target.pathname + target.search === currentURL()) { render(); return; }
  navigate(target.pathname + target.search);
});

// Escape on a form page = Cancel (onEscape is the form's cancel handler).
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || !current?.onEscape) return;
  // Escape in an open dialog (e.g. Delete balance) only closes the dialog.
  if (document.querySelector("dialog[open]")) return;
  current.onEscape();
});
