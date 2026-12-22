// Searchable multi-select dropdown built on top of a native <select multiple>.
// Like combobox.ts, the <select> stays in the DOM (hidden) and remains the
// source of truth: its selected options are what the page code reads and
// sets. A button shows a summary of the choice; it opens a panel with a
// search box, "Select all" / "Clear" (both act on the options the search
// shows) and a checkbox per option, under its <optgroup> heading. "change"
// fires once when the panel closes, if the choice changed, so a page that
// reloads on change does not reload on every tick.
// Usage: Multiselect.enhance(selectEl, { noun: "balance", nouns: "balances" })

declare global {
  interface HTMLSelectElement {
    /** Set by Multiselect.enhance. */
    _msel?: MultiselectHandle;
  }
}

export interface MultiselectHandle {
  button: HTMLButtonElement;
  /** Show the select's current options and choice. */
  sync: () => void;
  open: () => void;
  close: (focusButton: boolean) => void;
}

let seq = 0;

function enhance(sel: HTMLSelectElement, opts: { noun?: string; nouns?: string; label?: string } = {}): MultiselectHandle {
  if (sel._msel) return sel._msel;
  const id = "ms-" + (sel.id || ++seq);
  const noun = opts.noun || "item", nouns = opts.nouns || noun + "s";
  const title = opts.label || nouns[0].toUpperCase() + nouns.slice(1);

  const wrap = document.createElement("div");
  wrap.className = "msel";
  const button = document.createElement("button");
  button.type = "button";
  button.id = id + "-button";
  button.className = "msel-button";
  button.setAttribute("aria-haspopup", "true");
  button.setAttribute("aria-expanded", "false");
  button.setAttribute("aria-controls", id + "-panel");
  const summary = document.createElement("span");
  summary.className = "msel-summary";
  const caret = document.createElement("span");
  caret.className = "msel-caret";
  caret.setAttribute("aria-hidden", "true");
  caret.textContent = "▾";
  button.append(summary, caret);

  const panel = document.createElement("div");
  panel.id = id + "-panel";
  panel.className = "msel-panel";
  panel.hidden = true;
  const search = document.createElement("input");
  search.type = "search";
  search.className = "msel-search";
  search.placeholder = `Search ${nouns}…`;
  search.autocomplete = "off";
  search.spellcheck = false;
  search.setAttribute("aria-label", `Search ${nouns}`);
  const tools = document.createElement("div");
  tools.className = "msel-tools";
  const allBtn = document.createElement("button");
  allBtn.type = "button";
  allBtn.className = "secondary msel-all";
  const noneBtn = document.createElement("button");
  noneBtn.type = "button";
  noneBtn.className = "secondary msel-none";
  noneBtn.textContent = "Clear";
  const count = document.createElement("span");
  count.className = "msel-count muted";
  tools.append(allBtn, noneBtn, count);
  const list = document.createElement("ul");
  list.className = "msel-list";
  list.setAttribute("aria-label", title);
  panel.append(search, tools, list);
  wrap.append(button, panel);
  // Insert before the select so the wrapping <label> labels the button.
  sel.before(wrap);
  sel.hidden = true;
  sel.tabIndex = -1;
  sel.setAttribute("aria-hidden", "true");

  let shown: HTMLOptionElement[] = []; // options the search shows
  let before = ""; // the choice when the panel opened

  const options = () => [...sel.options].filter((o) => o.value !== "");
  const key = () => options().filter((o) => o.selected).map((o) => o.value).join(",");

  function optionMatches(o: HTMLOptionElement, q: string) {
    if (!q) return true;
    if (o.textContent.toLowerCase().includes(q)) return true;
    const g = o.parentElement;
    return !!(g instanceof HTMLOptGroupElement && (g.label || "").toLowerCase().includes(q));
  }

  function syncSummary() {
    const all = options(), chosen = all.filter((o) => o.selected);
    let text: string;
    if (!all.length) text = (sel.options[0] && sel.options[0].textContent) || `No ${nouns}`;
    else if (!chosen.length) text = `Choose ${nouns}`;
    else if (chosen.length === all.length && all.length > 1) text = `All ${nouns} (${all.length})`;
    else if (chosen.length <= 2) text = chosen.map((o) => o.dataset.short || o.textContent).join(", ");
    else text = `${chosen.length} ${nouns}`;
    summary.textContent = text;
    // Its own name: inside a <label>, the button would otherwise be named
    // by all of the label's text, the panel's included.
    button.setAttribute("aria-label", `${title}: ${text}`);
    button.title = chosen.map((o) => o.textContent).join("\n");
    button.disabled = sel.disabled || !all.length;
    count.textContent = `${chosen.length} of ${all.length} selected`;
  }

  function syncTools() {
    const q = search.value.trim();
    allBtn.textContent = q ? "Select matches" : "Select all";
    noneBtn.textContent = q ? "Clear matches" : "Clear";
    allBtn.disabled = !shown.length || shown.every((o) => o.selected);
    noneBtn.disabled = !shown.some((o) => o.selected);
  }

  function addOption(o: HTMLOptionElement, grouped: boolean) {
    const li = document.createElement("li");
    li.className = "msel-option" + (grouped ? " msel-grouped" : "");
    const label = document.createElement("label");
    const box = document.createElement("input");
    box.type = "checkbox";
    box.checked = o.selected;
    box.addEventListener("change", () => {
      o.selected = box.checked;
      syncSummary();
      syncTools();
    });
    label.append(box, document.createTextNode(o.textContent));
    li.append(label);
    list.append(li);
    shown.push(o);
  }

  function render() {
    const q = search.value.trim().toLowerCase();
    list.replaceChildren();
    shown = [];
    // Walk children so <optgroup> headings stay above their options.
    [...sel.children].forEach((node) => {
      if (node instanceof HTMLOptGroupElement) {
        const visible = [...node.children].filter((o): o is HTMLOptionElement => o instanceof HTMLOptionElement && o.value !== "" && optionMatches(o, q));
        if (!visible.length) return;
        const header = document.createElement("li");
        header.className = "msel-group";
        header.setAttribute("role", "presentation");
        header.textContent = node.label;
        list.append(header);
        visible.forEach((o) => addOption(o, true));
      } else if (node instanceof HTMLOptionElement && node.value !== "" && optionMatches(node, q)) {
        addOption(node, false);
      }
    });
    if (!shown.length) {
      const li = document.createElement("li");
      li.className = "msel-empty";
      li.textContent = "No matches";
      list.append(li);
    }
    syncTools();
  }

  function setShown(on: boolean) {
    for (const o of shown) o.selected = on;
    render();
    syncSummary();
  }

  function open() {
    if (button.disabled) return;
    before = key();
    search.value = "";
    render();
    panel.hidden = false;
    button.setAttribute("aria-expanded", "true");
    search.focus();
  }

  function close(focusButton: boolean) {
    if (panel.hidden) return;
    panel.hidden = true;
    button.setAttribute("aria-expanded", "false");
    if (focusButton) button.focus();
    if (key() !== before) sel.dispatchEvent(new Event("change", { bubbles: true }));
  }

  button.addEventListener("click", () => (panel.hidden ? open() : close(false)));
  // The widget usually sits in a <label>, whose control is the button: a
  // click on the panel's empty space or headings must not press it.
  panel.addEventListener("click", (ev) => {
    if (!(ev.target as Element).closest("label, input, button")) ev.preventDefault();
  });
  search.addEventListener("input", render);
  search.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") {
      // Enter in the search box: a single match is toggled; never submits.
      ev.preventDefault();
      if (shown.length === 1) {
        shown[0].selected = !shown[0].selected;
        render();
        syncSummary();
      }
    }
  });
  allBtn.addEventListener("click", () => setShown(true));
  noneBtn.addEventListener("click", () => setShown(false));
  // On the document, in the capture phase: focus may have left the panel
  // (a button that became disabled drops it), and the page's own Escape
  // (= Cancel) must not see this one.
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && !panel.hidden) {
      ev.preventDefault();
      ev.stopPropagation();
      close(true);
    }
  }, true);
  document.addEventListener("pointerdown", (ev) => { if (!wrap.contains(ev.target as Node)) close(false); });
  wrap.addEventListener("focusout", (ev) => {
    if (ev.relatedTarget && !wrap.contains(ev.relatedTarget as Node)) close(false);
  });

  // Keep in sync with script changes: replaced or (de)selected options.
  new MutationObserver(() => { syncSummary(); if (!panel.hidden) render(); })
    .observe(sel, { childList: true, subtree: true, attributes: true, attributeFilter: ["disabled"] });

  syncSummary();
  sel._msel = { button, sync: () => { syncSummary(); if (!panel.hidden) render(); }, open, close };
  return sel._msel;
}

export const Multiselect = { enhance };
