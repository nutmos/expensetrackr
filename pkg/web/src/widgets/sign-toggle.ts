// Signed amount fields (issue #196): inputmode="decimal" gives phones a keypad
// with no minus key (notably iOS), so inputs marked data-signed get a "±"
// button that flips the leading "-". It fires "input" so live previews (e.g.
// the asset sale total) update as if typed.
import { button, el, fireInput, withAttributes } from "../lib/dom";
import { isNegative, withoutSign } from "../lib/decimal";

function addSignToggle(input: HTMLInputElement) {
  const row = el("span", "signed-row");
  input.before(row);
  const toggle = withAttributes(button("±", "secondary sign-toggle", () => {
    const amount = input.value.trim();
    input.value = isNegative(amount) ? withoutSign(amount) : "-" + amount;
    fireInput(input);
    input.focus();
  }), { "aria-label": "Toggle negative" });
  toggle.title = "Make negative / positive";
  row.append(input, toggle);
}

document.addEventListener("DOMContentLoaded", () => {
  document.querySelectorAll<HTMLInputElement>("input[data-signed]").forEach(addSignToggle);
});
