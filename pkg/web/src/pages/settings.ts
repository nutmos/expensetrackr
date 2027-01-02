// Settings page (/settings): the signed-in user's own preferences, read and
// written through GET/PUT /api/users/:uid/preferences. The uid comes from
// /api/auth/me and is only used in the request URL, never shown. Below it,
// the password form and the API tokens section.
import type { APIToken, APITokenCreated, APITokenList, APITokenScope, Me, Preferences, Reply } from "../api";
import { currencyText, fillCurrencySelect, setCurrency } from "../lib/currencies";
import { fmtDateTime } from "../lib/dates";
import { $, $button, $form, $input, $select, $table, button, cell, el, labelCells } from "../lib/dom";
import { countOf } from "../lib/format";
import { clearErrors, showFieldErrors, statusLine, submitting } from "../lib/forms";
import { errText, getJSON, networkError, requestTracker, send, sendJSON } from "../lib/request";
import { route } from "../lib/router";
import { addCombobox, focusCombobox } from "../widgets/combobox";
import { actionsCell } from "../widgets/row-menu";

// ---- Preferences -----------------------------------------------------------

const form = $form("#settings-form");
const baseCurrencySelect = $select("#s-base-currency");
const addCurrencySelect = $select("#s-add-currency");
const chips = $("#s-currencies");
const setStatus = statusLine($("#s-form-status"));
const visits = requestTracker();
let preferencesURL: string | null = null; // of the signed-in user, once loaded
let currencies: string[] = []; // "Currencies you use" as edited (sorted codes)

// Shown as removable chips; added with the "Add a currency…" picker. Saved
// with the rest of the form.
function renderCurrencies() {
  chips.hidden = currencies.length === 0;
  chips.replaceChildren(...currencies.map((code) => {
    const chip = el("li");
    const removeBtn = button("×", "chip-remove", () => {
      currencies = currencies.filter((listed) => listed !== code);
      renderCurrencies();
      focusCombobox(addCurrencySelect);
    });
    removeBtn.setAttribute("aria-label", `Remove ${code}`);
    removeBtn.title = `Remove ${code}`;
    chip.append(el("span", "", currencyText(code)), removeBtn);
    return chip;
  }));
}

addCurrencySelect.addEventListener("change", () => {
  const code = addCurrencySelect.value;
  if (!code) return;
  if (!currencies.includes(code)) {
    currencies = [...currencies, code].sort();
    renderCurrencies();
  }
  addCurrencySelect.value = "";
});

function showPreferences(preferences: Preferences) {
  setCurrency(baseCurrencySelect, preferences.base_currency);
  currencies = [...(preferences.currencies || [])];
  renderCurrencies();
}

async function loadPreferences() {
  const isCurrent = visits.begin();
  clearErrors(form);
  setStatus("");
  form.hidden = true;
  try {
    const { res: meRes, body: me } = await getJSON<Me>("/api/auth/me");
    if (!meRes.ok) throw new Error(`status ${meRes.status}`);
    preferencesURL = `/api/users/${encodeURIComponent(me.uid)}/preferences`;
    $input("#p-username").value = me.username || "";
    const [{ res, body }] = await Promise.all([getJSON<Preferences>(preferencesURL), fillCurrencySelect(baseCurrencySelect), fillCurrencySelect(addCurrencySelect)]);
    if (!isCurrent()) return;
    if (!res.ok) {
      setStatus(body.error || `Could not load settings (${res.status})`, "bad");
      return;
    }
    addCurrencySelect.options[0].textContent = "Add a currency…";
    addCurrencySelect.value = "";
    showPreferences(body);
    form.hidden = false;
  } catch (err) {
    if (isCurrent()) setStatus("Could not load settings: " + errText(err), "bad");
  }
}

form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  clearErrors(form);
  const url = preferencesURL;
  if (!url) return;
  setStatus("Saving…");
  submitting($button("#s-submit-btn"), setStatus, async () => {
    const { res, body } = await sendJSON<Reply<Preferences>>("PUT", url, { base_currency: baseCurrencySelect.value, currencies });
    if (!res.ok) {
      showFieldErrors(form, body.fields);
      setStatus(body.error || `Could not save (${res.status})`, "bad");
      return;
    }
    showPreferences(body);
    setStatus("Settings saved.", "ok");
  });
});

// ---- Password (PUT /api/auth/password) -----------------------------------
// The server checks the current password and the rules; the two new-password
// fields are only compared here. Other sessions end; this one stays.
const passwordForm = $form("#password-form");
const currentPassword = $input("#p-current");
const newPassword = $input("#p-new");
const confirmPassword = $input("#p-confirm");
const setPasswordStatus = statusLine($("#p-form-status"));

function resetPasswordForm() {
  for (const input of [currentPassword, newPassword, confirmPassword]) input.value = "";
  clearErrors(passwordForm);
  setPasswordStatus("");
}

function passwordProblems() {
  const problems: Record<string, string> = {};
  if (!currentPassword.value) problems.current_password = "is required";
  if (!newPassword.value) problems.new_password = "is required";
  else if (newPassword.value !== confirmPassword.value) problems.confirm_password = "does not match the new password";
  return problems;
}

function tooManyAttempts(res: Response) {
  const seconds = Number(res.headers.get("Retry-After"));
  return "Too many wrong passwords. " + (seconds > 0 ? `Try again in ${countOf(Math.ceil(seconds / 60), "minute")}.` : "Try again later.");
}

passwordForm.addEventListener("submit", (ev) => {
  ev.preventDefault();
  clearErrors(passwordForm);
  const problems = passwordProblems();
  if (Object.keys(problems).length) {
    showFieldErrors(passwordForm, problems);
    setPasswordStatus("");
    return;
  }
  setPasswordStatus("Changing…");
  submitting($button("#p-submit-btn"), setPasswordStatus, async () => {
    const { res, body } = await sendJSON<Reply<object>>("PUT", "/api/auth/password", { current_password: currentPassword.value, new_password: newPassword.value });
    if (res.ok) {
      resetPasswordForm();
      setPasswordStatus("Password changed. Other devices were logged out.", "ok");
      return;
    }
    showFieldErrors(passwordForm, body.fields);
    setPasswordStatus(res.status === 429 ? tooManyAttempts(res) : body.error || `Could not change the password (${res.status})`, "bad");
    currentPassword.value = "";
  });
});

// ---- API tokens (GET/POST /api/tokens, DELETE /api/tokens/:uid) ----------
// Token uids are only used in request URLs, never shown. The plaintext is
// shown once, right after creation. Dates are device local time.
const tokenForm = $form("#token-form");
const tokenTable = $table("#token-table");
const newTokenInput = $input("#t-new-value");
const setTokenStatus = statusLine($("#t-form-status"));
const SCOPE_LABEL: Record<APITokenScope, string> = { read: "Read", write: "Write" };

function tokenRow(token: APIToken) {
  const row = el("tr");
  row.append(
    cell(token.name),
    cell(token.prefix + "…", "mono"),
    cell(token.scopes.map((scope) => SCOPE_LABEL[scope] || scope).join(", ")),
    cell(fmtDateTime(token.created_at), "time"),
    cell(fmtDateTime(token.last_used_at) || "Never", "time"),
    cell(fmtDateTime(token.expires_at) || "Never", "time"),
    actionsCell(button("Revoke", "danger", () => revoke(token))),
  );
  return row;
}

async function loadTokens() {
  try {
    const { res, body } = await getJSON<APITokenList>("/api/tokens");
    if (!res.ok) {
      setTokenStatus(body.error || `Could not load tokens (${res.status})`, "bad");
      return;
    }
    const tokens = body.tokens || [];
    $("#t-empty").hidden = tokens.length > 0;
    tokenTable.hidden = tokens.length === 0;
    $("tbody", tokenTable).replaceChildren(...tokens.map(tokenRow));
    labelCells(tokenTable);
  } catch (err) {
    setTokenStatus("Could not load tokens: " + errText(err), "bad");
  }
}

async function revoke(token: APIToken) {
  if (!confirm(`Revoke token “${token.name}”? Scripts using it will stop working.`)) return;
  try {
    const { res, body } = await send("DELETE", `/api/tokens/${encodeURIComponent(token.uid)}`);
    if (res.ok || res.status === 404) setTokenStatus(`Token “${token.name}” revoked.`, "ok");
    else setTokenStatus(body.error || `Could not revoke (${res.status})`, "bad");
  } catch (err) {
    setTokenStatus(networkError(err), "bad");
  }
  loadTokens();
}

function showNewToken(token: string) {
  newTokenInput.value = token;
  $("#t-copy-status").textContent = "";
  $("#t-new").hidden = !token;
}

tokenForm.addEventListener("submit", (ev) => {
  ev.preventDefault();
  clearErrors(tokenForm);
  setTokenStatus("Creating…");
  submitting($button("#t-submit-btn"), setTokenStatus, async () => {
    const days = $select("#t-expiry").value;
    const { res, body } = await sendJSON<Reply<APITokenCreated>>("POST", "/api/tokens", {
      name: $input("#t-name").value.trim(),
      scopes: $select("#t-scopes").value === "write" ? ["read", "write"] : ["read"],
      ...(days ? { expires_in_days: Number(days) } : {}),
    });
    if (!res.ok) {
      showFieldErrors(tokenForm, body.fields);
      setTokenStatus(body.error || `Could not create (${res.status})`, "bad");
      return;
    }
    showNewToken(body.token);
    $input("#t-name").value = "";
    setTokenStatus(`Token “${body.name}” created.`, "ok");
    loadTokens();
  });
});

$button("#t-copy-btn").addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText(newTokenInput.value);
    $("#t-copy-status").textContent = "Copied.";
  } catch {
    newTokenInput.select();
    $("#t-copy-status").textContent = "Press Ctrl+C (⌘C) to copy.";
  }
});

// ---- Init ----------------------------------------------------------------

for (const select of [baseCurrencySelect, addCurrencySelect, $select("#t-scopes"), $select("#t-expiry")]) addCombobox(select);

route("/settings", {
  view: "#view-settings", section: "settings", title: "Settings",
  enter: () => {
    showNewToken(""); // the secret is shown only once
    clearErrors(tokenForm);
    setTokenStatus("");
    resetPasswordForm();
    return Promise.all([loadPreferences(), loadTokens()]);
  },
});
