// Searchable multi-select dropdown built on top of a native <select multiple>,
// whose selected options are what the page code reads and sets. A button shows
// a summary of the choice; it opens a panel with a search box, "Select all" /
// "Clear" (both act on the options the search shows) and a checkbox per
// option. "change" fires once when the panel closes, if the choice changed,
// so a page that reloads on change does not reload on every tick.
import { button, el, fireChange, withAttributes } from "../lib/dom";
import { partsId, renderOptions, replaceSelect, watchOptions } from "./select-options";

/** nouns: what is chosen, e.g. "balances". Options may have a data-short text for the summary. */
export function addMultiselect(select: HTMLSelectElement, nouns: string): void {
  const id = partsId("ms", select);
  const title = nouns[0].toUpperCase() + nouns.slice(1);

  const summary = el("span", "msel-summary");
  const openBtn = withAttributes(button("", "msel-button"), {
    id: id + "-button", "aria-haspopup": "true", "aria-expanded": "false", "aria-controls": id + "-panel",
  });
  openBtn.append(summary, withAttributes(el("span", "msel-caret", "▾"), { "aria-hidden": "true" }));

  const panel = el("div", "msel-panel");
  panel.id = id + "-panel";
  panel.hidden = true;
  const search = withAttributes(el("input", "msel-search"), { "aria-label": `Search ${nouns}` });
  search.type = "search";
  search.placeholder = `Search ${nouns}…`;
  search.autocomplete = "off";
  search.spellcheck = false;
  const allBtn = button("", "secondary msel-all", () => setShown(true));
  const noneBtn = button("Clear", "secondary msel-none", () => setShown(false));
  const count = el("span", "msel-count muted");
  const tools = el("div", "msel-tools");
  tools.append(allBtn, noneBtn, count);
  const list = withAttributes(el("ul", "msel-list"), { "aria-label": title });
  panel.append(search, tools, list);
  const dropdown = el("div", "msel");
  dropdown.append(openBtn, panel);
  replaceSelect(select, dropdown);

  let shown: HTMLOptionElement[] = []; // options the search shows
  let choiceBefore = ""; // when the panel opened

  const isListed = (option: HTMLOptionElement) => option.value !== "";
  const options = () => [...select.options].filter(isListed);
  const chosen = () => options().filter((option) => option.selected);
  const choice = () => chosen().map((option) => option.value).join(",");

  function summaryText() {
    const all = options(), picked = chosen();
    if (!all.length) return select.options[0]?.textContent || `No ${nouns}`;
    if (!picked.length) return `Choose ${nouns}`;
    if (picked.length === all.length && all.length > 1) return `All ${nouns} (${all.length})`;
    if (picked.length <= 2) return picked.map((option) => option.dataset.short || option.textContent).join(", ");
    return `${picked.length} ${nouns}`;
  }

  function syncSummary() {
    const all = options(), picked = chosen();
    summary.textContent = summaryText();
    // Its own name: inside a <label>, the button would otherwise be named
    // by all of the label's text, the panel's included.
    openBtn.setAttribute("aria-label", `${title}: ${summary.textContent}`);
    openBtn.title = picked.map((option) => option.textContent).join("\n");
    openBtn.disabled = select.disabled || !all.length;
    count.textContent = `${picked.length} of ${all.length} selected`;
  }

  function syncTools() {
    const searching = search.value.trim() !== "";
    allBtn.textContent = searching ? "Select matches" : "Select all";
    noneBtn.textContent = searching ? "Clear matches" : "Clear";
    allBtn.disabled = shown.every((option) => option.selected);
    noneBtn.disabled = !shown.some((option) => option.selected);
  }

  function itemFor(option: HTMLOptionElement) {
    const checkbox = el("input");
    checkbox.type = "checkbox";
    checkbox.checked = option.selected;
    checkbox.addEventListener("change", () => {
      option.selected = checkbox.checked;
      syncSummary();
      syncTools();
    });
    const label = el("label");
    label.append(checkbox, option.textContent);
    const item = el("li", "msel-option");
    item.append(label);
    return item;
  }

  function render() {
    shown = renderOptions(select, list, search.value, { prefix: "msel", isListed, itemFor });
    syncTools();
  }

  function sync() {
    syncSummary();
    if (!panel.hidden) render();
  }

  function setShown(on: boolean) {
    for (const option of shown) option.selected = on;
    render();
    syncSummary();
  }

  function open() {
    if (openBtn.disabled) return;
    choiceBefore = choice();
    search.value = "";
    render();
    panel.hidden = false;
    openBtn.setAttribute("aria-expanded", "true");
    search.focus();
  }

  function close(focusButton: boolean) {
    if (panel.hidden) return;
    panel.hidden = true;
    openBtn.setAttribute("aria-expanded", "false");
    if (focusButton) openBtn.focus();
    if (choice() !== choiceBefore) fireChange(select);
  }

  openBtn.addEventListener("click", () => (panel.hidden ? open() : close(false)));
  // The dropdown usually sits in a <label>, whose control is the button: a
  // click on the panel's empty space or headings must not press it.
  panel.addEventListener("click", (ev) => {
    if (!(ev.target as Element).closest("label, input, button")) ev.preventDefault();
  });
  search.addEventListener("input", render);
  search.addEventListener("keydown", (ev) => {
    if (ev.key !== "Enter") return;
    // Enter in the search box: a single match is toggled; never submits.
    ev.preventDefault();
    if (shown.length === 1) setShown(!shown[0].selected);
  });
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
  document.addEventListener("pointerdown", (ev) => { if (!dropdown.contains(ev.target as Node)) close(false); });
  dropdown.addEventListener("focusout", (ev) => {
    if (ev.relatedTarget && !dropdown.contains(ev.relatedTarget as Node)) close(false);
  });

  // Keep in sync with script changes: replaced options, and a choice made by
  // the page (syncMultiselect).
  watchOptions(select, ["disabled"], sync);
  select.addEventListener(SYNC_EVENT, sync);
  select.addEventListener(CLOSE_EVENT, () => close(false));
  syncSummary();
}

const SYNC_EVENT = "msel-sync", CLOSE_EVENT = "msel-close";
/** Shows a choice that a script made by setting option.selected, which fires no event. */
export const syncMultiselect = (select: HTMLSelectElement): boolean => select.dispatchEvent(new Event(SYNC_EVENT));
/** Closes the panel if it is open. */
export const closeMultiselect = (select: HTMLSelectElement): boolean => select.dispatchEvent(new Event(CLOSE_EVENT));
