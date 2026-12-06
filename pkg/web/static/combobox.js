// Searchable dropdown (combobox) built on top of a native <select>.
// The <select> stays in the DOM (hidden) and remains the source of truth:
// its value is what the form code reads/sets and what gets submitted, and it
// still fires "change". The combobox only shows option labels, never values.
// Usage: Combobox.enhance(selectEl, { clearable: true })
// Plain vanilla JS, no dependencies.
(function () {
  "use strict";

  const valueDesc = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value");
  let seq = 0;

  function enhance(sel, opts = {}) {
    if (sel._combo) return sel._combo;
    const id = "cb-" + (sel.id || ++seq);
    const clearable = !!opts.clearable;

    const wrap = document.createElement("div");
    wrap.className = "combo";
    const input = document.createElement("input");
    input.type = "text";
    input.id = id + "-input";
    input.className = "combo-input";
    input.autocomplete = "off";
    input.spellcheck = false;
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-expanded", "false");
    input.setAttribute("aria-controls", id + "-list");
    if (sel.required) input.setAttribute("aria-required", "true");
    const toggle = document.createElement("button");
    toggle.type = "button";
    toggle.className = "combo-toggle";
    toggle.tabIndex = -1;
    toggle.setAttribute("aria-label", "Show options");
    toggle.textContent = "▾";
    const clear = document.createElement("button");
    clear.type = "button";
    clear.className = "combo-clear";
    clear.tabIndex = -1;
    clear.setAttribute("aria-label", "Clear selection");
    clear.textContent = "×";
    clear.hidden = true;
    const list = document.createElement("ul");
    list.id = id + "-list";
    list.className = "combo-list";
    list.setAttribute("role", "listbox");
    list.hidden = true;
    wrap.append(input, clear, toggle, list);
    // Insert before the select so the wrapping <label> labels the input
    // (a label's control is its first labelable descendant).
    sel.before(wrap);
    sel.hidden = true;
    sel.tabIndex = -1;
    sel.setAttribute("aria-hidden", "true");

    let shown = []; // [{value, text, el}]
    let active = -1;
    // Set while a mouse pick is in progress: the option is hidden on
    // mousedown, so the click that follows lands on whatever was under it,
    // often the field's own <label>, which would click the input and open
    // the list again. Cleared once that click has gone by.
    let picking = false;

    const options = () => [...sel.options];
    const selected = () => sel.options[sel.selectedIndex] || null;
    const placeholderText = () => { const o = options().find((x) => x.value === ""); return o ? o.textContent : ""; };

    function syncInput() {
      const o = selected();
      input.value = o && o.value !== "" ? o.textContent : "";
      input.placeholder = placeholderText();
      clear.hidden = !clearable || !o || o.value === "" || sel.disabled;
      input.disabled = sel.disabled;
      input.classList.toggle("invalid", sel.classList.contains("invalid"));
    }

    function setActive(i) {
      shown.forEach((s, j) => s.el.setAttribute("aria-selected", j === i ? "true" : "false"));
      shown.forEach((s, j) => s.el.classList.toggle("active", j === i));
      active = i;
      if (i >= 0 && shown[i]) {
        input.setAttribute("aria-activedescendant", shown[i].el.id);
        shown[i].el.scrollIntoView({ block: "nearest" });
      } else input.removeAttribute("aria-activedescendant");
    }

    function optionMatches(o, q) {
      if (!q) return true;
      if (o.textContent.toLowerCase().includes(q)) return true;
      const g = o.parentElement;
      return !!(g && g.tagName === "OPTGROUP" && (g.label || "").toLowerCase().includes(q));
    }

    function addOption(o, idx) {
      const li = document.createElement("li");
      li.id = `${id}-opt-${idx}`;
      li.className = "combo-option" + (o.value === "" ? " combo-none" : "");
      if (o.parentElement && o.parentElement.tagName === "OPTGROUP") li.classList.add("combo-grouped");
      li.setAttribute("role", "option");
      li.textContent = o.textContent;
      li.addEventListener("mousedown", (ev) => {
        ev.preventDefault();
        picking = true;
        document.addEventListener("mouseup", () => setTimeout(() => { picking = false; }), { once: true });
        choose(o.value);
      });
      list.append(li);
      shown.push({ value: o.value, el: li });
    }

    function render(filter) {
      const q = (filter || "").trim().toLowerCase();
      list.replaceChildren();
      shown = [];
      let idx = 0;
      // Walk children so <optgroup> headings stay above their options.
      // Keyboard navigation only uses `shown` (real options), never headers.
      [...sel.children].forEach((node) => {
        if (node.tagName === "OPTGROUP") {
          const visible = [...node.children].filter((o) => {
            if (o.tagName !== "OPTION") return false;
            if (o.value === "" && (!clearable || q)) return false;
            return optionMatches(o, q);
          });
          if (!visible.length) return;
          const header = document.createElement("li");
          header.className = "combo-group";
          header.setAttribute("role", "presentation");
          header.textContent = node.label;
          list.append(header);
          visible.forEach((o) => addOption(o, idx++));
        } else if (node.tagName === "OPTION") {
          if (node.value === "" && (!clearable || q)) return; // placeholder only as "clear" choice
          if (!optionMatches(node, q)) return;
          addOption(node, idx++);
        }
      });
      if (!shown.length) {
        const li = document.createElement("li");
        li.className = "combo-empty";
        li.setAttribute("role", "option");
        li.setAttribute("aria-disabled", "true");
        li.textContent = "No matches";
        list.append(li);
      }
      const cur = shown.findIndex((s) => s.value === sel.value && s.value !== "");
      setActive(q ? (shown.length ? 0 : -1) : cur);
    }

    function open(filter) {
      if (sel.disabled) return;
      render(filter);
      list.hidden = false;
      input.setAttribute("aria-expanded", "true");
    }

    function close() {
      list.hidden = true;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
      active = -1;
    }

    function choose(value) {
      const changed = sel.value !== value;
      valueDesc.set.call(sel, value);
      close();
      syncInput();
      if (changed) sel.dispatchEvent(new Event("change", { bubbles: true }));
    }

    input.addEventListener("input", () => open(input.value));
    input.addEventListener("click", () => { if (list.hidden && !picking) open(""); });
    input.addEventListener("focus", () => input.select());
    input.addEventListener("keydown", (ev) => {
      const isOpen = !list.hidden;
      switch (ev.key) {
        case "ArrowDown":
          ev.preventDefault();
          if (!isOpen) open("");
          else if (shown.length) setActive(Math.min(active + 1, shown.length - 1));
          break;
        case "ArrowUp":
          ev.preventDefault();
          if (!isOpen) open("");
          else if (shown.length) setActive(Math.max(active - 1, 0));
          break;
        case "Enter":
          if (isOpen) {
            ev.preventDefault();
            if (active >= 0 && shown[active]) choose(shown[active].value);
          }
          break;
        case "Escape":
          if (isOpen) {
            ev.preventDefault();
            ev.stopPropagation(); // don't trigger the page's Escape = Cancel
            close();
            syncInput();
          }
          break;
        case "Tab":
          if (isOpen) close(); // blur then commits or restores
          break;
      }
    });
    input.addEventListener("blur", () => {
      // Clearing the text of an optional field clears the selection;
      // otherwise unfinished typing is discarded.
      if (clearable && input.value.trim() === "" && sel.value !== "") choose("");
      else { close(); syncInput(); }
    });
    toggle.addEventListener("mousedown", (ev) => {
      ev.preventDefault();
      if (list.hidden) { input.focus(); open(""); } else { close(); syncInput(); }
    });
    clear.addEventListener("mousedown", (ev) => { ev.preventDefault(); choose(""); input.focus(); });

    // Keep in sync with script changes: sel.value = ..., replaced options,
    // error class, disabled state, form.reset().
    Object.defineProperty(sel, "value", {
      configurable: true,
      get() { return valueDesc.get.call(this); },
      set(v) { valueDesc.set.call(this, v); syncInput(); },
    });
    new MutationObserver(() => { syncInput(); if (!list.hidden) render(input.value === (selected() || {}).textContent ? "" : input.value); })
      .observe(sel, { childList: true, subtree: true, attributes: true, attributeFilter: ["class", "disabled"] });
    if (sel.form) sel.form.addEventListener("reset", () => setTimeout(syncInput));

    syncInput();
    sel._combo = { input, sync: syncInput, open, close };
    return sel._combo;
  }

  // Searchable multi-select (issue: balance movement of several balances).
  // Renders chips for the chosen items and a type-to-filter list with
  // checkboxes. Usage:
  //   const m = Combobox.multi(container, { placeholder, label, onChange });
  //   m.setItems([{ group: "Cash", items: [{ value, text }] }]);
  //   m.values = ["uid", ...];  // or read it
  // onChange(values) fires after the user adds or removes an item.
  function multi(container, opts = {}) {
    const id = "ms-" + (container.id || ++seq);
    let groups = [];
    let chosen = [];
    let shown = [];
    let active = -1;

    container.classList.add("combo", "msel");
    const box = document.createElement("div");
    box.className = "msel-box";
    const chips = document.createElement("span");
    chips.className = "msel-chips";
    const input = document.createElement("input");
    input.type = "text";
    input.id = id + "-input";
    input.className = "msel-input";
    input.autocomplete = "off";
    input.spellcheck = false;
    input.placeholder = opts.placeholder || "Search…";
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-expanded", "false");
    input.setAttribute("aria-controls", id + "-list");
    if (opts.label) input.setAttribute("aria-label", opts.label);
    const toggle = document.createElement("button");
    toggle.type = "button";
    toggle.className = "combo-toggle";
    toggle.tabIndex = -1;
    toggle.setAttribute("aria-label", "Show options");
    toggle.textContent = "▾";
    const list = document.createElement("ul");
    list.id = id + "-list";
    list.className = "combo-list";
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-multiselectable", "true");
    list.hidden = true;
    box.append(chips, input);
    container.replaceChildren(box, toggle, list);

    const all = () => groups.flatMap((g) => g.items);
    const textOf = (v) => (all().find((i) => i.value === v) || {}).text || v;
    const emit = () => { if (opts.onChange) opts.onChange(chosen.slice()); };

    function drawChips() {
      chips.replaceChildren();
      for (const v of chosen) {
        const c = document.createElement("span");
        c.className = "msel-chip";
        c.append(document.createTextNode(textOf(v)));
        const x = document.createElement("button");
        x.type = "button";
        x.className = "msel-chip-x";
        x.setAttribute("aria-label", "Remove " + textOf(v));
        x.textContent = "×";
        x.addEventListener("mousedown", (ev) => ev.preventDefault());
        x.addEventListener("click", (ev) => { ev.stopPropagation(); toggleValue(v); });
        c.append(x);
        chips.append(c);
      }
      input.placeholder = chosen.length ? "" : (opts.placeholder || "Search…");
    }

    function setActive(i) {
      shown.forEach((s, j) => s.el.classList.toggle("active", j === i));
      active = i;
      if (i >= 0 && shown[i]) {
        input.setAttribute("aria-activedescendant", shown[i].el.id);
        shown[i].el.scrollIntoView({ block: "nearest" });
      } else input.removeAttribute("aria-activedescendant");
    }

    function render() {
      const q = input.value.trim().toLowerCase();
      list.replaceChildren();
      shown = [];
      let idx = 0;
      for (const g of groups) {
        const gm = (g.group || "").toLowerCase().includes(q);
        const items = g.items.filter((i) => !q || gm || i.text.toLowerCase().includes(q));
        if (!items.length) continue;
        if (g.group) {
          const h = document.createElement("li");
          h.className = "combo-group";
          h.setAttribute("role", "presentation");
          h.textContent = g.group;
          list.append(h);
        }
        for (const it of items) {
          const li = document.createElement("li");
          li.id = `${id}-opt-${idx++}`;
          li.className = "combo-option msel-option" + (g.group ? " combo-grouped" : "");
          li.setAttribute("role", "option");
          const on = chosen.includes(it.value);
          li.setAttribute("aria-selected", on ? "true" : "false");
          const mark = document.createElement("span");
          mark.className = "msel-check";
          mark.setAttribute("aria-hidden", "true");
          mark.textContent = on ? "✓" : "";
          li.append(mark, document.createTextNode(it.text));
          li.addEventListener("mousedown", (ev) => { ev.preventDefault(); toggleValue(it.value); });
          list.append(li);
          shown.push({ value: it.value, el: li });
        }
      }
      if (!shown.length) {
        const li = document.createElement("li");
        li.className = "combo-empty";
        li.textContent = "No matches";
        list.append(li);
      }
      setActive(q && shown.length ? 0 : Math.min(active, shown.length - 1));
    }

    function open() {
      render();
      list.hidden = false;
      input.setAttribute("aria-expanded", "true");
    }
    function close() {
      list.hidden = true;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
      active = -1;
    }

    function toggleValue(v) {
      chosen = chosen.includes(v) ? chosen.filter((x) => x !== v) : [...chosen, v];
      drawChips();
      if (!list.hidden) {
        const keep = active;
        render();
        setActive(Math.min(keep, shown.length - 1));
      }
      emit();
    }

    box.addEventListener("click", () => { input.focus(); if (list.hidden) open(); });
    input.addEventListener("input", () => { active = -1; open(); });
    input.addEventListener("keydown", (ev) => {
      const isOpen = !list.hidden;
      switch (ev.key) {
        case "ArrowDown":
          ev.preventDefault();
          if (!isOpen) open(); else if (shown.length) setActive(Math.min(active + 1, shown.length - 1));
          break;
        case "ArrowUp":
          ev.preventDefault();
          if (!isOpen) open(); else if (shown.length) setActive(Math.max(active - 1, 0));
          break;
        case "Enter":
          ev.preventDefault(); // never submit the form from here
          if (isOpen && active >= 0 && shown[active]) toggleValue(shown[active].value);
          break;
        case "Backspace":
          if (input.value === "" && chosen.length) toggleValue(chosen[chosen.length - 1]);
          break;
        case "Escape":
          if (isOpen) { ev.preventDefault(); ev.stopPropagation(); close(); }
          break;
        case "Tab":
          close();
          break;
      }
    });
    input.addEventListener("blur", () => { close(); input.value = ""; });
    toggle.addEventListener("mousedown", (ev) => {
      ev.preventDefault();
      if (list.hidden) { input.focus(); open(); } else close();
    });

    const api = {
      input,
      setItems(g) {
        groups = g || [];
        const ok = new Set(all().map((i) => i.value));
        chosen = chosen.filter((v) => ok.has(v));
        drawChips();
        if (!list.hidden) render();
      },
      get values() { return chosen.slice(); },
      set values(v) {
        const ok = new Set(all().map((i) => i.value));
        chosen = [...new Set(v || [])].filter((x) => ok.has(x));
        drawChips();
        if (!list.hidden) render();
      },
    };
    drawChips();
    return api;
  }

  window.Combobox = { enhance, multi };
})();
