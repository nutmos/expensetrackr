// Authentication (issues #30, #32): the Log in and Create account pages, and
// what is shown to whom.
//
// Signed-out visitors always get the Log in page (/login). A separate
// Create account page (/register) is reachable from it only while
// registration is open, i.e. on first run when no account exists yet (the
// server answers GET /api/auth/me with 401 code setup_required). Creating
// the account does not sign in: the user then logs in on /login. Deep links
// go to /login?next=<original URL> and return there after logging in.
// Only the display name / username is shown, never uids.
import type { ApiError, Me, Reply } from "../api";
import { $, $button, $form, $input, $link, isPlainClick } from "../lib/dom";
import { clearErrors, showFieldErrors } from "../lib/forms";
import { getJSON, networkError, send, sendJSON } from "../lib/request";
import { currentURL, hideViews, setTitle, startRouter, stopRouter } from "../lib/router";

type User = Pick<Me, "display_name" | "username">;

const REGISTRATION_CLOSED = "Registration is closed. Ask an existing user to create an account for you.";

const form = $form("#login-form");
const usernameInput = $input("#login-username");
const passwordInput = $input("#login-password");
const displayNameInput = $input("#login-display");
const errorBox = $("#login-error");

let signedIn = false;
let setupMode = false;        // current page is Create account
let registrationOpen = false; // from setup_required

// ---- URLs ------------------------------------------------------------------

const isAuthPath = (path: string) => path === "/login" || path === "/register";

// Only same-site app paths are valid return targets.
function safeNext(next: string | null) {
  if (!next || next[0] !== "/" || next.startsWith("//") || next.startsWith("/\\")) return "";
  const path = new URL(next, location.origin).pathname;
  return isAuthPath(path) || path.startsWith("/api/") || path.startsWith("/static/") ? "" : next;
}
const nextParam = () => safeNext(new URLSearchParams(location.search).get("next"));
const authURL = (path: "/login" | "/register", next = nextParam()) => path + (next ? "?next=" + encodeURIComponent(next) : "");
const replaceURL = (url: string) => history.replaceState(null, "", url);

// ---- Signed in or out ------------------------------------------------------

function showApp() {
  if (isAuthPath(location.pathname)) replaceURL(nextParam() || "/transactions");
  startRouter();
}

function signIn(user: User) {
  signedIn = true;
  $("#view-login").hidden = true;
  $("#app-nav").hidden = false;
  $("#user-name").textContent = user.display_name || user.username || "";
  $("#user-bar").hidden = false;
  showApp();
}

// Show the signed-out page for the current URL. Anything other than
// /login or /register becomes /login?next=<that URL>.
function showAuth(notice = "") {
  signedIn = false;
  stopRouter();
  if (!isAuthPath(location.pathname)) {
    const next = safeNext(currentURL());
    replaceURL(authURL("/login", next === "/" ? "" : next));
  } else if (location.pathname === "/register" && !registrationOpen) {
    replaceURL(authURL("/login"));
    notice = notice || REGISTRATION_CLOSED;
  }
  setupMode = location.pathname === "/register";
  const title = setupMode ? "Create account" : "Log in";
  hideViews();
  $("#app-nav").hidden = true;
  $("#user-bar").hidden = true;
  $("#user-name").textContent = "";
  $("#login-title").textContent = title;
  // Rules only matter when choosing credentials (#150).
  $button("#username-info").hidden = !setupMode;
  setUsernameHint(false);
  $("#password-rules").hidden = !setupMode;
  $("#login-notice").textContent = notice;
  $("#login-notice").hidden = !notice;
  $("#login-display-row").hidden = !setupMode;
  passwordInput.autocomplete = setupMode ? "new-password" : "current-password";
  $button("#login-submit").textContent = title;
  // Switch button: login -> Create account only while registration is open;
  // register -> back to Log in always.
  const switchLink = $link("#auth-switch-btn");
  $("#auth-switch-hint").textContent = setupMode ? "Already have an account?" : "No account yet — create one to get started.";
  switchLink.textContent = setupMode ? "Back to log in" : "Create account";
  switchLink.href = authURL(setupMode ? "/login" : "/register");
  $("#auth-switch").hidden = !setupMode && !registrationOpen;
  errorBox.hidden = true;
  passwordInput.value = "";
  clearErrors(form);
  updatePasswordRules(false);
  setTitle(title);
  $("#view-login").hidden = false;
  usernameInput.focus();
}


// ---- Create account: username (i) hint and password checklist (#150) ----
// Mirrors pkg/auth.CheckPasswordRules: 8..72 bytes (bcrypt's limit), so the
// length is measured in UTF-8 bytes like the server does.
const PASSWORD_RULES = {
  min: (byteLength: number) => byteLength >= 8,
  max: (byteLength: number) => byteLength <= 72,
};
const utf8 = new TextEncoder();

function setUsernameHint(open: boolean) {
  $button("#username-info").setAttribute("aria-expanded", String(open));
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
  const password = passwordInput.value;
  const byteLength = utf8.encode(password).length;
  let ok = true;
  $("#password-rules").querySelectorAll<HTMLElement>("li[data-rule]").forEach((rule) => {
    const met = PASSWORD_RULES[rule.dataset.rule as keyof typeof PASSWORD_RULES](byteLength);
    ok = ok && met;
    const unmet = !met && (strict || (password !== "" && rule.dataset.rule === "max"));
    rule.classList.toggle("met", password !== "" && met);
    rule.classList.toggle("unmet", unmet);
  });
  return ok;
}
passwordInput.addEventListener("input", () => {
  if (setupMode) updatePasswordRules(false);
});

// setup: no account exists yet.
function showLogin(setup: boolean) { registrationOpen = setup; showAuth(); }

// Switching between Log in and Create account (no full reload).
$link("#auth-switch-btn").addEventListener("click", (ev) => {
  if (!isPlainClick(ev)) return;
  ev.preventDefault();
  ev.stopPropagation();
  history.pushState(null, "", (ev.currentTarget as HTMLAnchorElement).getAttribute("href"));
  showAuth();
});

window.addEventListener("popstate", () => { if (signedIn) showApp(); else showAuth(); });

// Any API 401 (expired / revoked session) drops back to the login view.
const nativeFetch = window.fetch.bind(window);
window.fetch = async (input, init) => {
  const res = await nativeFetch(input, init);
  const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
  if (res.status === 401 && signedIn && url.startsWith("/api/") && !url.startsWith("/api/auth/")) {
    res.clone().json().then((body: Partial<ApiError> | null) => showLogin(body?.code === "setup_required"), () => showLogin(false));
  }
  return res;
};

// ---- Submit ----------------------------------------------------------------

function showError(text: string) {
  errorBox.textContent = text;
  errorBox.hidden = false;
}

// Creating an account does not log in (#165): go to Log in with the new
// username filled in, and let the user sign in themselves.
function accountCreated(username: string) {
  registrationOpen = false; // now that an account exists
  replaceURL(authURL("/login"));
  showAuth("Account created. Log in with your new username and password.");
  usernameInput.value = username;
  displayNameInput.value = "";
  passwordInput.focus();
}

async function submitCredentials() {
  const username = usernameInput.value.trim(), displayName = displayNameInput.value.trim();
  const { res, body } = await sendJSON<Reply<User>>("POST", setupMode ? "/api/auth/register" : "/api/auth/login", {
    username, password: passwordInput.value, ...(setupMode && displayName ? { display_name: displayName } : {}),
  });
  if (res.ok) {
    passwordInput.value = "";
    if (setupMode) accountCreated(body.username || username);
    else signIn(body);
    return;
  }
  if (res.status === 422) showFieldErrors(form, body.fields);
  if (res.status === 403 && body.code === "registration_closed") {
    registrationOpen = false;
    replaceURL(authURL("/login"));
    showAuth(REGISTRATION_CLOSED);
    return;
  }
  showError(body.error === "validation failed" ? "Please fix the fields above." : body.error || "Something went wrong.");
  passwordInput.value = "";
  updatePasswordRules(false);
  passwordInput.focus();
}

form.addEventListener("submit", async (ev) => {
  ev.preventDefault();
  clearErrors(form);
  errorBox.hidden = true;
  if (setupMode && !updatePasswordRules(true)) {
    passwordInput.classList.add("invalid");
    passwordInput.focus();
    return;
  }
  const submitBtn = $button("#login-submit");
  submitBtn.disabled = true;
  try {
    await submitCredentials();
  } catch (err) {
    showError(networkError(err));
  } finally {
    submitBtn.disabled = false;
  }
});

$button("#logout-btn").addEventListener("click", async () => {
  await send("POST", "/api/auth/logout").catch(() => {});
  registrationOpen = false;
  history.pushState(null, "", "/login");
  showAuth();
});

// Start once every page has registered its routes.
document.addEventListener("DOMContentLoaded", async () => {
  try {
    const { res, body } = await getJSON<Me>("/api/auth/me");
    if (res.ok) signIn(body);
    else showLogin(body.code === "setup_required");
  } catch (_) {
    showLogin(false);
  }
});
