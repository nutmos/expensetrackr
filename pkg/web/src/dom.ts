// Typed element lookups. index.html is fixed and has every element the code
// asks for, so these return the element itself, not `T | null`: a wrong
// selector fails on first use. Where an element may really be missing, use
// querySelector and check.

/** The first element matching sel. Pass T when it is more than an HTMLElement. */
export function $<T extends Element = HTMLElement>(sel: string, root: ParentNode = document): T {
  return root.querySelector(sel) as T;
}
export const $input = (sel: string, root?: ParentNode): HTMLInputElement => $(sel, root);
export const $select = (sel: string, root?: ParentNode): HTMLSelectElement => $(sel, root);
export const $button = (sel: string, root?: ParentNode): HTMLButtonElement => $(sel, root);
export const $form = (sel: string): HTMLFormElement => $(sel);
export const $link = (sel: string): HTMLAnchorElement => $(sel);
export const $table = (sel: string): HTMLTableElement => $(sel);

/** The message of anything thrown. */
export function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}
