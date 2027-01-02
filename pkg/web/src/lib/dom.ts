// Finding and building elements. All user data goes through textContent (or an
// input's .value), never innerHTML.
//
// Lookups: index.html is fixed and has every element the code asks for, so
// these return the element itself, not `T | null`: a wrong selector fails on
// first use. Where an element may really be missing, use querySelector and
// check.

/** The first element matching selector. Pass T when it is more than an HTMLElement. */
export function $<T extends Element = HTMLElement>(selector: string, root: ParentNode = document): T {
  return root.querySelector(selector) as T;
}
export const $input = (selector: string, root?: ParentNode): HTMLInputElement => $(selector, root);
export const $select = (selector: string, root?: ParentNode): HTMLSelectElement => $(selector, root);
export const $button = (selector: string, root?: ParentNode): HTMLButtonElement => $(selector, root);
export const $form = (selector: string): HTMLFormElement => $(selector);
export const $link = (selector: string): HTMLAnchorElement => $(selector);
export const $table = (selector: string): HTMLTableElement => $(selector);

/** A new element with a class and text. */
export function el<K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string): HTMLElementTagNameMap[K] {
  const element = document.createElement(tag);
  if (className) element.className = className;
  if (text !== undefined) element.textContent = text;
  return element;
}

/** A <span> explained by a tooltip. */
export function titledSpan(className: string, text: string, title: string): HTMLSpanElement {
  const span = el("span", className, text);
  span.title = title;
  return span;
}

export function svgEl<K extends keyof SVGElementTagNameMap>(tag: K, attributes: Record<string, string | number>, text?: string): SVGElementTagNameMap[K] {
  const element = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [name, value] of Object.entries(attributes)) element.setAttribute(name, String(value));
  if (text !== undefined) element.textContent = text;
  return element;
}

/** Sets attributes on an element and returns it. */
export function withAttributes<T extends Element>(element: T, attributes: Record<string, string>): T {
  for (const [name, value] of Object.entries(attributes)) element.setAttribute(name, value);
  return element;
}

/** A button that never submits its form. */
export function button(text: string, className: string, onClick?: (ev: MouseEvent) => void): HTMLButtonElement {
  const element = el("button", className, text);
  element.type = "button";
  if (onClick) element.addEventListener("click", onClick);
  return element;
}

/** An in-app link (handled by the router; still a real href for new tabs). */
export function link(text: string, href: string, className?: string): HTMLAnchorElement {
  const anchor = el("a", className, text);
  anchor.href = href;
  return anchor;
}

export function option(value: string, text: string): HTMLOptionElement {
  const element = el("option", "", text);
  element.value = value;
  return element;
}

export const hasOption = (select: HTMLSelectElement, value: string): boolean =>
  [...select.options].some((candidate) => candidate.value === value);

/** Selects value if the select offers it, else its empty choice. */
export function selectIfOffered(select: HTMLSelectElement, value: string): void {
  select.value = value && hasOption(select, value) ? value : "";
}

// ---- Tables ----------------------------------------------------------------

export const cell = (text: string, className?: string): HTMLTableCellElement => el("td", className, text);

/** A column's heading: its text, class and, for a column without text, its accessible name. */
export type Column = readonly [text: string, className?: string, ariaLabel?: string];

export function headRow(columns: readonly Column[]): HTMLTableRowElement {
  const row = el("tr");
  for (const [text, className, ariaLabel] of columns) {
    const heading = el("th", className, text);
    if (ariaLabel) heading.setAttribute("aria-label", ariaLabel);
    row.append(heading);
  }
  return row;
}

/** Fills a table with its heading and rows, labelled for narrow screens (see labelCells). */
export function fillTable(table: HTMLTableElement, columns: readonly Column[], rows: HTMLTableRowElement[], totals?: HTMLTableRowElement): void {
  const head = el("thead"), body = el("tbody");
  head.append(headRow(columns));
  body.append(...rows);
  table.append(head, body);
  if (totals) {
    const foot = el("tfoot");
    foot.append(totals);
    table.append(foot);
  }
  labelCells(table);
}

/** The table in the box that scrolls it sideways when it is too wide. */
export function scrollable(table: HTMLTableElement): HTMLDivElement {
  const wrap = el("div", "table-wrap");
  wrap.append(table);
  return wrap;
}

/**
 * Copies each column header's text onto the row's cells as data-label, so the
 * narrow-screen card layout (style.css) can show "Label  value" lines (issue
 * #171). Call after the rows are rendered.
 */
export function labelCells(table: HTMLTableElement): void {
  const labels = [...table.querySelectorAll("thead th")].map((heading) => (heading.textContent ?? "").trim());
  for (const row of table.querySelectorAll<HTMLTableRowElement>("tbody tr, tfoot tr")) {
    [...row.cells].forEach((rowCell, i) => { if (labels[i]) rowCell.dataset.label = labels[i]; });
  }
}

// ---- Events ----------------------------------------------------------------

/** Tells listeners that a script changed a field, as if the user had typed. */
export const fireInput = (input: HTMLInputElement): boolean => input.dispatchEvent(new Event("input", { bubbles: true }));
export const fireChange = (select: HTMLSelectElement): boolean => select.dispatchEvent(new Event("change", { bubbles: true }));

/** A click that should follow a link here: not one that opens a new tab or window. */
export const isPlainClick = (ev: MouseEvent): boolean =>
  ev.button === 0 && !ev.metaKey && !ev.ctrlKey && !ev.shiftKey && !ev.altKey;

/** Runs onWrite whenever a script sets field.value, which fires no event. */
export function watchValue<T extends HTMLInputElement | HTMLSelectElement>(field: T, onWrite: () => void): (value: string) => void {
  const native = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(field), "value")!;
  Object.defineProperty(field, "value", {
    configurable: true,
    get: () => native.get!.call(field),
    set: (value: string) => { native.set!.call(field, value); onWrite(); },
  });
  // Sets the value without calling onWrite.
  return (value) => native.set!.call(field, value);
}
