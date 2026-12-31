// What the form pages share: status lines, field errors, edit conflicts and
// the submit button.
import { $ } from "./dom";
import { networkError } from "./request";

/** Class of a status line: green, red or plain. */
export type StatusKind = "ok" | "bad" | "";
export type SetStatus = (text: string, kind?: StatusKind) => void;

/** The setter of a form's status line. */
export const statusLine = (line: HTMLElement): SetStatus => (text, kind = "") => {
  line.textContent = text;
  line.className = kind;
};

/**
 * Runs work, a request, with its button disabled. If it throws, the status
 * line says that the network failed.
 */
export async function submitting(btn: HTMLButtonElement, setStatus: SetStatus, work: () => Promise<void>): Promise<void> {
  btn.disabled = true;
  try {
    await work();
  } catch (err) {
    setStatus(networkError(err), "bad");
  } finally {
    btn.disabled = false;
  }
}

// ---- Field errors ----------------------------------------------------------

export function clearErrors(form: HTMLElement): void {
  form.querySelectorAll(".err").forEach((errorEl) => (errorEl.textContent = ""));
  form.querySelectorAll("input, select").forEach((input) => input.classList.remove("invalid"));
}

// Keep unfamiliar API messages intact so specific validation details survive.
function fieldErrorText(name: string, message: string): string {
  const field = name.replace(/^splits\[\d+\]\./, "");
  if (field === "to_balance_uid" && message === "must differ from balance_uid") {
    return "Choose a different account";
  }
  if (message === "is required" || message.startsWith("is required for ")) {
    switch (field) {
      case "balance_uid": return "Choose an account";
      case "to_balance_uid": return "Choose a destination account";
      case "category_uid": return "Choose a category";
      case "amount": return "Enter an amount";
    }
  }
  return message;
}

// Field errors from a 422 body next to the matching inputs (by name).
export function showFieldErrors(form: HTMLElement, fields: Record<string, string> | undefined): void {
  for (const [name, message] of Object.entries(fields || {})) {
    const errorEl = form.querySelector(`.err[data-for="${CSS.escape(name)}"]`);
    if (errorEl) errorEl.textContent = fieldErrorText(name, message);
    const input = form.querySelector(`[name="${CSS.escape(name)}"]`);
    if (input) input.classList.add("invalid");
  }
}

// ---- Edit conflicts (409 version_conflict) ---------------------------------

function showConflict(box: HTMLElement, text: string, onReload: () => void): void {
  $(".conflict-msg", box).textContent = text;
  $(".conflict-reload", box).onclick = onReload;
  box.hidden = false;
}
export function hideConflict(box: HTMLElement): void { box.hidden = true; }

/**
 * Says that the record changed after the page was opened, and what was not
 * done; reload loads it again.
 */
export const changeReporter = (box: HTMLElement, setStatus: SetStatus, reload: (uid: string) => void) =>
  (uid: string, text: string, status: string): void => {
    showConflict(box, text, () => reload(uid));
    setStatus(status, "bad");
  };
