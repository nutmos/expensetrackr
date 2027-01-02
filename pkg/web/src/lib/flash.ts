// Flash messages: the outcome of a form page, shown once on the next list.

interface Flash {
  list: string;
  text: string;
  uid?: string;
  more?: HTMLAnchorElement;
}
let pending: Flash | null = null;

/** Leaves a message for a list. uid: the row to highlight; more: a link shown after the text. */
export function setFlash(list: string, text: string, uid?: string, more?: HTMLAnchorElement): void {
  pending = { list, text, uid, more };
}

const flashBox = (list: string) => document.querySelector<HTMLElement>(`#flash-${list}`);

/** Shows a message on the list that is open now. */
export function showFlash(list: string, text: string, { bad = false, more }: { bad?: boolean; more?: HTMLAnchorElement } = {}): HTMLElement | null {
  const box = flashBox(list);
  if (!box) return null;
  box.textContent = text;
  if (more) box.append(" ", more);
  box.className = bad ? "flash bad" : "flash";
  box.hidden = false;
  return box;
}

export function hideFlash(list: string): void {
  const box = flashBox(list);
  if (box) box.hidden = true;
}

/**
 * Shows (and consumes) the message for any of lists in #flash-<target>;
 * returns the uid to highlight.
 */
export function takeFlash(lists: string | string[], target = [lists].flat()[0]): string | null {
  if (!pending || ![lists].flat().includes(pending.list)) {
    hideFlash(target);
    return null;
  }
  const { text, more, uid } = pending;
  pending = null;
  showFlash(target, text, { more });
  return uid || null;
}
