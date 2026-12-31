// Row actions menu (issue #276). One "⋯" button per table row opens a small
// menu (Edit, Share), so a row's actions take one narrow column instead of
// three buttons that pushed past the card. Delete lives on the edit page
// only. The menu is a single element in <body> placed with position: fixed,
// so the table's scrolling wrapper does not clip it. Keyboard: Enter/Space/↓
// open it on the first item, ↑/↓ move, Escape closes and returns focus, Tab
// closes.
import { button, el, link, withAttributes } from "../lib/dom";
import { checkIcon, dotsIcon, pencilIcon, shareIcon } from "../lib/icons";
import { share } from "../lib/share";
import type { ShareInfo } from "../lib/share";

export interface RowMenuOptions {
  /** The record's edit page. */
  editHref: string;
  /** What Share hands over; read on click, so it reflects the current data. */
  shareInfo: () => ShareInfo;
  /** Names the record for screen readers, e.g. "Actions for 30.00 USD, Mistake". */
  label: string;
  /** Adds Confirm (a planned transaction). */
  onConfirm?: () => void;
}

let menuEl: HTMLElement | null = null;
let openTrigger: HTMLElement | null = null;

function closeMenu(focusTrigger: boolean) {
  if (!menuEl || menuEl.hidden) return;
  menuEl.hidden = true;
  menuEl.replaceChildren();
  const trigger = openTrigger;
  openTrigger = null;
  if (trigger) {
    trigger.setAttribute("aria-expanded", "false");
    trigger.closest("tr")?.classList.remove("menu-open");
    if (focusTrigger) trigger.focus();
  }
}

function placeMenu() {
  if (!openTrigger || !menuEl) return;
  const triggerBox = openTrigger.getBoundingClientRect();
  const menuBox = menuEl.getBoundingClientRect();
  const gap = 4;
  // Right edges line up (the button sits at the row's end); open upward
  // when there is no room below.
  const left = Math.max(8, Math.min(triggerBox.right - menuBox.width, window.innerWidth - menuBox.width - 8));
  let top = triggerBox.bottom + gap;
  if (top + menuBox.height > window.innerHeight - 8 && triggerBox.top - gap - menuBox.height >= 8) top = triggerBox.top - gap - menuBox.height;
  menuEl.style.left = `${Math.round(left)}px`;
  menuEl.style.top = `${Math.round(top)}px`;
}

function ensureMenu() {
  if (menuEl) return menuEl;
  const menu = withAttributes(el("div", "row-menu"), { role: "menu" });
  menuEl = menu;
  menu.hidden = true;
  document.body.append(menu);
  menu.addEventListener("keydown", (ev) => {
    const items = [...menu.querySelectorAll<HTMLElement>('[role="menuitem"]')];
    const i = items.indexOf(document.activeElement as HTMLElement);
    if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
      ev.preventDefault();
      const step = ev.key === "ArrowDown" ? 1 : -1;
      items[(i + step + items.length) % items.length]?.focus();
    } else if (ev.key === "Home" || ev.key === "End") {
      ev.preventDefault();
      items[ev.key === "Home" ? 0 : items.length - 1]?.focus();
    } else if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation(); // not the page's Escape = Cancel
      closeMenu(true);
    } else if (ev.key === "Tab") {
      closeMenu(true);
    }
  });
  document.addEventListener("pointerdown", (ev) => {
    if (menu.hidden) return;
    const target = ev.target as Node;
    if (menu.contains(target) || openTrigger?.contains(target)) return;
    closeMenu(false);
  });
  // The menu is fixed to the viewport: on scroll it follows its button,
  // and closes once the button has left the screen.
  const follow = () => {
    if (menu.hidden || !openTrigger) return;
    const triggerBox = openTrigger.getBoundingClientRect();
    if (!openTrigger.isConnected || triggerBox.bottom < 0 || triggerBox.top > window.innerHeight) closeMenu(false);
    else placeMenu();
  };
  window.addEventListener("scroll", follow, { capture: true, passive: true });
  window.addEventListener("resize", follow);
  window.addEventListener("popstate", () => closeMenu(false));
  return menu;
}

function openMenu(trigger: HTMLElement, build: () => HTMLElement[], focusFirst: boolean) {
  const menu = ensureMenu();
  closeMenu(false);
  openTrigger = trigger;
  menu.replaceChildren(...build());
  menu.setAttribute("aria-label", trigger.getAttribute("aria-label") || "Actions");
  menu.hidden = false;
  trigger.setAttribute("aria-expanded", "true");
  trigger.closest("tr")?.classList.add("menu-open");
  placeMenu();
  if (focusFirst) menu.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
}

/** One item: its icon and text, on a button or link. */
function menuItem<T extends HTMLElement>(item: T, icon: SVGElement, text: string): T {
  item.append(icon, el("span", "", text));
  return withAttributes(item, { role: "menuitem" });
}

/** A row's actions button. */
export function rowMenu({ editHref, shareInfo, label, onConfirm }: RowMenuOptions): HTMLButtonElement {
  const trigger = withAttributes(button("", "row-menu-btn"), { "aria-haspopup": "menu", "aria-expanded": "false", "aria-label": label });
  trigger.title = onConfirm ? "Confirm, edit or share" : "Edit or share";
  trigger.append(dotsIcon());

  const build = () => {
    const edit = menuItem(link("", editHref, "row-menu-item"), pencilIcon(), "Edit");
    edit.addEventListener("click", () => closeMenu(false));

    const shareItem = menuItem(button("", "row-menu-item", async () => {
      await share(shareItem, shareInfo());
      // Leave "Copied ✓" up long enough to read, then close.
      setTimeout(() => { if (openTrigger === trigger) closeMenu(true); }, 900);
    }), shareIcon(), "Share");
    shareItem.title = "Copy a link and reference to this record, e.g. for an AI agent";

    if (!onConfirm) return [edit, shareItem];
    const confirm = menuItem(button("", "row-menu-item", () => {
      closeMenu(true); // so that closing the dialog returns here too
      onConfirm();
    }), checkIcon(), "Confirm…");
    return [confirm, edit, shareItem];
  };

  trigger.addEventListener("click", (ev) => {
    if (openTrigger === trigger) { closeMenu(false); return; }
    // detail is 0 for a keyboard "click" (Enter/Space): focus the first item.
    openMenu(trigger, build, ev.detail === 0);
  });
  trigger.addEventListener("keydown", (ev) => {
    if (ev.key === "ArrowDown" && openTrigger !== trigger) {
      ev.preventDefault();
      openMenu(trigger, build, true);
    } else if (ev.key === "Escape" && openTrigger === trigger) {
      ev.preventDefault();
      ev.stopPropagation();
      closeMenu(true);
    }
  });
  return trigger;
}

/** The last cell of a row: its actions. */
export function actionsCell(...actions: HTMLElement[]): HTMLTableCellElement {
  const actionsTd = el("td", "actions-cell");
  actionsTd.append(...actions);
  return actionsTd;
}
