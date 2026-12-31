// Settings page (/settings): the signed-in user's own preferences, read and
// written through GET/PUT /api/users/:uid/preferences. The uid comes from
// /api/auth/me and is only used in the request URL, never shown. Below it,
// the API tokens section manages personal API tokens.
import type { ApiError, APIToken, APITokenCreated, APITokenList, APITokenScope, Me, Preferences, Reply } from "./api";
import { Combobox } from "./combobox";
import { $, $button, $form, $input, $select, $table, errText } from "./dom";
import { App } from "./router";
import type { StatusKind } from "./router";

const { clearErrors, showFieldErrors } = App;
const form = $form("#settings-form");
const sel = $select("#s-base-currency");
const addSel = $select("#s-add-currency");
const chips = $("#s-currencies");
let path: string | null = null; // /api/users/<uid>/preferences of the signed-in user
let gen = 0;
let mine: string[] = []; // the currencies list being edited (sorted codes)

function setStatus(text: string, kind?: StatusKind) { App.setStatus($("#s-form-status"), text, kind); }

// ---- Currencies you use (preferences.currencies) ---------------------------
// Shown as removable chips; added with the "Add a currency…" picker. Saved
// with the rest of the form.
function renderCurrencies() {
  chips.replaceChildren();
  chips.hidden = mine.length === 0;
  for (const code of mine) {
    const li = document.createElement("li");
    const label = document.createElement("span");
    label.textContent = App.currencyText(code);
    const rm = App.button("×", "chip-remove", () => {
      mine = mine.filter((c) => c !== code);
      renderCurrencies();
      addSel._combo?.input.focus();
    });
    rm.setAttribute("aria-label", `Remove ${code}`);
    rm.title = `Remove ${code}`;
    li.append(label, rm);
    chips.append(li);
  }
}

addSel.addEventListener("change", () => {
  const code = addSel.value;
  if (!code) return;
  if (!mine.includes(code)) {
    mine = [...mine, code].sort();
    renderCurrencies();
  }
  addSel.value = "";
});

async function enter() {
  const my = ++gen;
  clearErrors(form);
  setStatus("");
  form.hidden = true;
  try {
    const me: Me = await fetch("/api/auth/me").then((r) => (r.ok ? r.json() : Promise.reject(new Error(`status ${r.status}`))));
    path = `/api/users/${encodeURIComponent(me.uid)}/preferences`;
    $input("#p-username").value = me.username || "";
    const [res] = await Promise.all([fetch(path), App.fillCurrencySelect(sel), App.fillCurrencySelect(addSel)]);
    const prefs: Reply<Preferences> = await res.json().catch(() => ({}));
    if (my !== gen) return;
    if (!res.ok) {
      setStatus(prefs.error || `Could not load settings (${res.status})`, "bad");
      return;
    }
    App.setCurrency(sel, prefs.base_currency);
    addSel.options[0].textContent = "Add a currency…";
    addSel.value = "";
    mine = [...(prefs.currencies || [])];
    renderCurrencies();
    form.hidden = false;
  } catch (err) {
    if (my === gen) setStatus("Could not load settings: " + errText(err), "bad");
  }
}

form.addEventListener("submit", async (ev) => {
  ev.preventDefault();
  clearErrors(form);
  if (!path) return;
  const btn = $button("#s-submit-btn");
  btn.disabled = true;
  setStatus("Saving…");
  try {
    const res = await fetch(path, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ base_currency: sel.value, currencies: mine }),
    });
    const body: Reply<Preferences> = await res.json().catch(() => ({}));
    if (res.ok) {
      App.setCurrency(sel, body.base_currency);
      mine = [...(body.currencies || [])];
      renderCurrencies();
      setStatus("Settings saved.", "ok");
    } else {
      showFieldErrors(form, body.fields);
      setStatus(body.error || `Could not save (${res.status})`, "bad");
    }
  } catch (err) {
    setStatus("Network error: " + errText(err), "bad");
  } finally {
    btn.disabled = false;
  }
});

Combobox.enhance(sel);
Combobox.enhance(addSel);

// ---- Password (PUT /api/auth/password) -----------------------------------
// The server checks the current password and the rules; the two new-password
// fields are only compared here. Other sessions end; this one stays.
const pForm = $form("#password-form");
const pwFields = ["#p-current", "#p-new", "#p-confirm"];

function setPwStatus(text: string, kind?: StatusKind) { App.setStatus($("#p-form-status"), text, kind); }

function resetPasswordForm() {
  for (const id of pwFields) $input(id).value = "";
  clearErrors(pForm);
  setPwStatus("");
}

pForm.addEventListener("submit", async (ev) => {
  ev.preventDefault();
  clearErrors(pForm);
  const current = $input("#p-current").value;
  const next = $input("#p-new").value;
  const fields: Record<string, string> = {};
  if (!current) fields.current_password = "is required";
  if (!next) fields.new_password = "is required";
  else if (next !== $input("#p-confirm").value) fields.confirm_password = "does not match the new password";
  if (Object.keys(fields).length) {
    showFieldErrors(pForm, fields);
    setPwStatus("");
    return;
  }
  const btn = $button("#p-submit-btn");
  btn.disabled = true;
  setPwStatus("Changing…");
  try {
    const res = await fetch("/api/auth/password", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ current_password: current, new_password: next }),
    });
    if (res.ok) {
      resetPasswordForm();
      setPwStatus("Password changed. Other devices were logged out.", "ok");
      return;
    }
    const body: Partial<ApiError> = await res.json().catch(() => ({}));
    showFieldErrors(pForm, body.fields);
    if (res.status === 429) {
      const secs = Number(res.headers.get("Retry-After"));
      const wait = secs > 0 ? ` Try again in ${Math.ceil(secs / 60)} minute${secs > 60 ? "s" : ""}.` : " Try again later.";
      setPwStatus("Too many wrong passwords." + wait, "bad");
    } else {
      setPwStatus(body.error || `Could not change the password (${res.status})`, "bad");
    }
    $input("#p-current").value = "";
  } catch (err) {
    setPwStatus("Network error: " + errText(err), "bad");
  } finally {
    btn.disabled = false;
  }
});

// ---- API tokens (GET/POST /api/tokens, DELETE /api/tokens/:uid) ----------
// Token uids are only used in request URLs, never shown. The plaintext is
// shown once, right after creation. Dates are device local time.
const tForm = $form("#token-form");
const tBody = $("#token-table tbody");
const scopeLabels: Record<APITokenScope, string> = { read: "Read", write: "Write" };

function setTokenStatus(text: string, kind?: StatusKind) { App.setStatus($("#t-form-status"), text, kind); }

function shownDate(s: string) {
  if (!s) return "";
  return App.fmtDateTime(s);
}

function renderTokens(list: APIToken[]) {
  tBody.replaceChildren();
  $("#t-empty").hidden = list.length > 0;
  $table("#token-table").hidden = list.length === 0;
  for (const t of list) {
    const tr = document.createElement("tr");
    const actions = App.cell("", "actions-cell");
    actions.append(App.button("Revoke", "danger", () => revoke(t)));
    tr.append(
      App.cell(t.name),
      App.cell(t.prefix + "…", "mono"),
      App.cell(t.scopes.map((s) => scopeLabels[s] || s).join(", ")),
      App.cell(shownDate(t.created_at), "time"),
      App.cell(t.last_used_at ? shownDate(t.last_used_at) : "Never", "time"),
      App.cell(t.expires_at ? shownDate(t.expires_at) : "Never", "time"),
      actions,
    );
    tBody.append(tr);
  }
  App.labelCells($table("#token-table"));
}

async function loadTokens() {
  try {
    const res = await fetch("/api/tokens");
    const body: Reply<APITokenList> = await res.json().catch(() => ({}));
    if (!res.ok) {
      setTokenStatus(body.error || `Could not load tokens (${res.status})`, "bad");
      return;
    }
    renderTokens(body.tokens || []);
  } catch (err) {
    setTokenStatus("Could not load tokens: " + errText(err), "bad");
  }
}

async function revoke(t: APIToken) {
  if (!confirm(`Revoke token “${t.name}”? Scripts using it will stop working.`)) return;
  try {
    const res = await fetch(`/api/tokens/${encodeURIComponent(t.uid)}`, { method: "DELETE" });
    if (res.ok || res.status === 404) {
      setTokenStatus(`Token “${t.name}” revoked.`, "ok");
    } else {
      const body: Partial<ApiError> = await res.json().catch(() => ({}));
      setTokenStatus(body.error || `Could not revoke (${res.status})`, "bad");
    }
  } catch (err) {
    setTokenStatus("Network error: " + errText(err), "bad");
  }
  loadTokens();
}

tForm.addEventListener("submit", async (ev) => {
  ev.preventDefault();
  clearErrors(tForm);
  const btn = $button("#t-submit-btn");
  const scope = $select("#t-scopes").value;
  const days = $select("#t-expiry").value;
  const payload: { name: string; scopes: APITokenScope[]; expires_in_days?: number } = { name: $input("#t-name").value.trim(), scopes: scope === "write" ? ["read", "write"] : ["read"] };
  if (days) payload.expires_in_days = Number(days);
  btn.disabled = true;
  setTokenStatus("Creating…");
  try {
    const res = await fetch("/api/tokens", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    const body: Reply<APITokenCreated> = await res.json().catch(() => ({}));
    if (res.ok) {
      $input("#t-new-value").value = body.token;
      $("#t-copy-status").textContent = "";
      $("#t-new").hidden = false;
      $input("#t-name").value = "";
      setTokenStatus(`Token “${body.name}” created.`, "ok");
      loadTokens();
    } else {
      showFieldErrors(tForm, body.fields);
      setTokenStatus(body.error || `Could not create (${res.status})`, "bad");
    }
  } catch (err) {
    setTokenStatus("Network error: " + errText(err), "bad");
  } finally {
    btn.disabled = false;
  }
});

$button("#t-copy-btn").addEventListener("click", async () => {
  const input = $input("#t-new-value");
  try {
    await navigator.clipboard.writeText(input.value);
    $("#t-copy-status").textContent = "Copied.";
  } catch {
    input.select();
    $("#t-copy-status").textContent = "Press Ctrl+C (⌘C) to copy.";
  }
});

Combobox.enhance($select("#t-scopes"));
Combobox.enhance($select("#t-expiry"));

async function enterSettings() {
  $("#t-new").hidden = true; // the secret is shown only once
  $input("#t-new-value").value = "";
  clearErrors(tForm);
  setTokenStatus("");
  resetPasswordForm();
  await Promise.all([enter(), loadTokens()]);
}

App.route("/settings", { view: "#view-settings", section: "settings", title: "Settings", enter: enterSettings });
