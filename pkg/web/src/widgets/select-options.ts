// What the dropdowns built on a native <select> share (combobox.ts,
// multiselect.ts): the <select> stays in the DOM, hidden, and remains the
// source of truth; the dropdown lists its options under their <optgroup>
// headings, filtered by a search.
import { el, withAttributes } from "../lib/dom";

let created = 0;
/** An id for a dropdown's parts, from the select's own when it has one. */
export const partsId = (prefix: string, select: HTMLSelectElement): string => `${prefix}-${select.id || ++created}`;

/**
 * Puts the dropdown in place of its select: before it, so the wrapping
 * <label> labels the dropdown (a label's control is its first labelable
 * descendant).
 */
export function replaceSelect(select: HTMLSelectElement, dropdown: HTMLElement): void {
  select.before(dropdown);
  select.hidden = true;
  select.tabIndex = -1;
  select.setAttribute("aria-hidden", "true");
}

/** Whether the option's text or its group's heading contains query (lower case). */
function matches(option: HTMLOptionElement, query: string) {
  const group = option.parentElement instanceof HTMLOptGroupElement ? option.parentElement.label : "";
  return [option.textContent, group].some((text) => text.toLowerCase().includes(query));
}

export interface OptionListParts {
  /** Prefix of the list's classes: <prefix>-group, <prefix>-grouped, <prefix>-empty. */
  prefix: string;
  /** Whether to list an option at all, whatever the search. */
  isListed: (option: HTMLOptionElement) => boolean;
  /** The <li> of an option. */
  itemFor: (option: HTMLOptionElement, i: number) => HTMLLIElement;
}

/**
 * Fills list with the select's options that match search, keeping the
 * headings above their options, and returns the options shown.
 */
export function renderOptions(select: HTMLSelectElement, list: HTMLElement, search: string, { prefix, isListed, itemFor }: OptionListParts): HTMLOptionElement[] {
  const query = search.trim().toLowerCase();
  const shown = [...select.options].filter((option) => isListed(option) && matches(option, query));
  list.replaceChildren();
  let lastGroup: Element | null = null;
  shown.forEach((option, i) => {
    const group = option.parentElement instanceof HTMLOptGroupElement ? option.parentElement : null;
    if (group && group !== lastGroup) list.append(withAttributes(el("li", `${prefix}-group`, group.label), { role: "presentation" }));
    lastGroup = group;
    const item = itemFor(option, i);
    if (group) item.classList.add(`${prefix}-grouped`);
    list.append(item);
  });
  if (!shown.length) list.append(el("li", `${prefix}-empty`, "No matches"));
  return shown;
}

/** Runs onChange when a script changes the select's options or these attributes. */
export function watchOptions(select: HTMLSelectElement, attributeFilter: string[], onChange: () => void): void {
  new MutationObserver(onChange).observe(select, { childList: true, subtree: true, attributes: true, attributeFilter });
}
