// Searchable dropdown (combobox) built on top of a native <select>, whose
// value is what the form code reads and sets and what gets submitted, and
// which still fires "change". The combobox only shows option labels, never
// values.
import { button, el, fireChange, watchValue, withAttributes } from "../lib/dom";
import { partsId, renderOptions, replaceSelect, watchOptions } from "./select-options";

const inputs = new WeakMap<HTMLSelectElement, HTMLInputElement>();

/** Focuses the text field of an enhanced select. */
export function focusCombobox(select: HTMLSelectElement): void { inputs.get(select)?.focus(); }

/** clearable: the choice is optional, so it can be emptied again. */
export function addCombobox(select: HTMLSelectElement, { clearable = false } = {}): void {
  if (inputs.has(select)) return;
  const id = partsId("cb", select);

  const input = withAttributes(el("input", "combo-input"), {
    role: "combobox", "aria-autocomplete": "list", "aria-expanded": "false", "aria-controls": id + "-list",
  });
  input.type = "text";
  input.id = id + "-input";
  input.autocomplete = "off";
  input.spellcheck = false;
  if (select.required) input.setAttribute("aria-required", "true");
  const toggle = withAttributes(button("▾", "combo-toggle"), { "aria-label": "Show options", tabindex: "-1" });
  const clear = withAttributes(button("×", "combo-clear"), { "aria-label": "Clear selection", tabindex: "-1" });
  clear.hidden = true;
  const list = withAttributes(el("ul", "combo-list"), { id: id + "-list", role: "listbox" });
  list.hidden = true;
  const dropdown = el("div", "combo");
  dropdown.append(input, clear, toggle, list);
  replaceSelect(select, dropdown);

  let shown: { value: string; item: HTMLElement }[] = [];
  let active = -1;
  // Set while a mouse pick is in progress: the option is hidden on
  // mousedown, so the click that follows lands on whatever was under it,
  // often the field's own <label>, which would click the input and open
  // the list again. Cleared once that click has gone by.
  let picking = false;

  const selected = () => select.options[select.selectedIndex] || null;

  function syncInput() {
    const chosen = selected()?.value ? selected() : null;
    input.value = chosen ? chosen.textContent : "";
    input.placeholder = [...select.options].find((option) => option.value === "")?.textContent ?? "";
    clear.hidden = !clearable || !chosen || select.disabled;
    input.disabled = select.disabled;
    input.classList.toggle("invalid", select.classList.contains("invalid"));
  }

  function setActive(index: number) {
    shown.forEach(({ item }, i) => {
      item.setAttribute("aria-selected", String(i === index));
      item.classList.toggle("active", i === index);
    });
    active = index;
    const item = shown[index]?.item;
    if (item) {
      input.setAttribute("aria-activedescendant", item.id);
      item.scrollIntoView({ block: "nearest" });
    } else input.removeAttribute("aria-activedescendant");
  }

  function itemFor(option: HTMLOptionElement, i: number) {
    const item = withAttributes(el("li", "combo-option", option.textContent), { id: `${id}-opt-${i}`, role: "option" });
    if (option.value === "") item.classList.add("combo-none");
    item.addEventListener("mousedown", (ev) => {
      ev.preventDefault();
      picking = true;
      document.addEventListener("mouseup", () => setTimeout(() => { picking = false; }), { once: true });
      choose(option.value);
    });
    shown.push({ value: option.value, item });
    return item;
  }

  // Keyboard navigation only uses `shown` (real options), never headings.
  function render(search: string) {
    const searching = search.trim() !== "";
    shown = [];
    renderOptions(select, list, search, {
      prefix: "combo",
      isListed: (option) => option.value !== "" || (clearable && !searching), // the placeholder only as "clear" choice
      itemFor,
    });
    if (!shown.length) withAttributes(list.lastElementChild!, { role: "option", "aria-disabled": "true" });
    const selectedIndex = shown.findIndex(({ value }) => value === select.value && value !== "");
    setActive(searching ? (shown.length ? 0 : -1) : selectedIndex);
  }

  function open(search = "") {
    if (select.disabled) return;
    render(search);
    list.hidden = false;
    input.setAttribute("aria-expanded", "true");
  }

  function close() {
    list.hidden = true;
    input.setAttribute("aria-expanded", "false");
    input.removeAttribute("aria-activedescendant");
    active = -1;
  }

  // Closes without choosing: unfinished typing is discarded.
  function dismiss() {
    close();
    syncInput();
  }

  function choose(value: string) {
    const changed = select.value !== value;
    setValue(value);
    dismiss();
    if (changed) fireChange(select);
  }

  function moveActive(step: number) {
    if (list.hidden) open();
    else if (shown.length) setActive(Math.max(0, Math.min(active + step, shown.length - 1)));
  }

  input.addEventListener("input", () => open(input.value));
  input.addEventListener("click", () => { if (list.hidden && !picking) open(); });
  input.addEventListener("focus", () => input.select());
  input.addEventListener("keydown", (ev) => {
    const isOpen = !list.hidden;
    switch (ev.key) {
      case "ArrowDown":
      case "ArrowUp":
        ev.preventDefault();
        moveActive(ev.key === "ArrowDown" ? 1 : -1);
        break;
      case "Enter":
        if (isOpen) {
          ev.preventDefault();
          if (shown[active]) choose(shown[active].value);
        }
        break;
      case "Escape":
        if (isOpen) {
          ev.preventDefault();
          ev.stopPropagation(); // don't trigger the page's Escape = Cancel
          dismiss();
        }
        break;
      case "Tab":
        if (isOpen) close(); // blur then commits or restores
        break;
    }
  });
  input.addEventListener("blur", () => {
    // Clearing the text of an optional field clears the selection.
    if (clearable && input.value.trim() === "" && select.value !== "") choose("");
    else dismiss();
  });
  toggle.addEventListener("mousedown", (ev) => {
    ev.preventDefault();
    if (list.hidden) { input.focus(); open(); } else dismiss();
  });
  clear.addEventListener("mousedown", (ev) => { ev.preventDefault(); choose(""); input.focus(); });

  // Keep in sync with script changes: select.value = ..., replaced options,
  // error class, disabled state, form.reset().
  const setValue = watchValue(select, syncInput);
  watchOptions(select, ["class", "disabled"], () => {
    syncInput();
    if (!list.hidden) render(input.value === selected()?.textContent ? "" : input.value);
  });
  select.form?.addEventListener("reset", () => setTimeout(syncInput));

  syncInput();
  inputs.set(select, input);
}
