// Calculator amount fields (issue #206). Inputs marked data-calc accept
// arithmetic such as "120+35.50*2" as well as plain numbers (expression.ts).
// An expression is replaced by its result, rounded half up to the currency's
// decimals, when the field loses focus, on Enter or "=", and before the form
// is submitted. While it is typed, "= result" is previewed under the field.
// Inputs marked data-calc="keypad" also get a calculator button that opens an
// on-screen keypad, since phone decimal keypads have no + − × ÷ keys.
import { button, el, fireInput, withAttributes } from "../lib/dom";
import { evaluate, isExpression, resultText } from "./expression";

interface Calculator {
  preview: HTMLElement;
  keypad?: HTMLElement;
  toggle?: HTMLButtonElement;
}
const calculators = new WeakMap<HTMLInputElement, Calculator>();

const CANNOT_CALCULATE = "Can’t calculate this; use numbers with + − × ÷ and ( ).";

// Decimals to round a field's result to: 2 unless the page provides a lookup
// (the transaction form: those of the field's currency).
let scaleOf: (input: HTMLInputElement) => number = () => 2;
export function setCalculatorScale(lookup: (input: HTMLInputElement) => number): void { scaleOf = lookup; }

// Result text for an input's current expression, or null if it is not one
// (undefined if it is one that cannot be calculated).
function resultFor(input: HTMLInputElement) {
  if (!isExpression(input.value)) return null;
  const value = evaluate(input.value);
  return value ? resultText(value, scaleOf(input)) : undefined;
}

const errorBoxOf = (input: HTMLInputElement) =>
  (input.form && input.name ? input.form.querySelector(`.err[data-for="${input.name}"]`) : null);

// Replace an expression with its result. Returns false if it could not be
// calculated (the field is then marked with an error).
function calculate(input: HTMLInputElement) {
  const result = resultFor(input);
  const errorBox = errorBoxOf(input);
  if (result === undefined) {
    input.classList.add("invalid");
    if (errorBox) errorBox.textContent = CANNOT_CALCULATE;
    return false;
  }
  const preview = calculators.get(input)?.preview;
  if (preview) preview.textContent = "";
  if (result === null) return true;
  input.value = result;
  input.classList.remove("invalid");
  if (errorBox?.textContent === CANNOT_CALCULATE) errorBox.textContent = "";
  fireInput(input); // live previews and conversions listen for it
  return true;
}

function showPreview(input: HTMLInputElement, preview: HTMLElement) {
  const result = resultFor(input);
  preview.textContent = result === null ? "" : `= ${result ?? "…"}`;
}

// ---- On-screen keypad ------------------------------------------------------
// Its buttons append to the field's text (no focus change, so the phone's own
// keyboard stays closed).
const KEYS = [
  ["7", "8", "9", "÷"],
  ["4", "5", "6", "×"],
  ["1", "2", "3", "−"],
  ["0", ".", "⌫", "+"],
  ["C", "(", ")", "="],
];
const KEY_LABEL: Partial<Record<string, string>> = { "⌫": "Backspace", "C": "Clear", "÷": "Divide", "×": "Multiply", "−": "Minus", "+": "Plus", "=": "Calculate" };

function press(input: HTMLInputElement, key: string) {
  if (key === "=") { calculate(input); return; }
  if (key === "C") input.value = "";
  else if (key === "⌫") input.value = input.value.slice(0, -1);
  else input.value += key;
  input.classList.remove("invalid");
  fireInput(input);
}

function keypadFor(input: HTMLInputElement) {
  const keypad = withAttributes(el("div", "calc-keypad"), { role: "group", "aria-label": "Calculator keypad" });
  keypad.hidden = true;
  for (const key of KEYS.flat()) {
    const className = /[0-9.]/.test(key) ? "secondary" : key === "=" ? "calc-eq" : "secondary calc-op";
    const keyBtn = button(key, className, () => press(input, key));
    const label = KEY_LABEL[key];
    if (label) keyBtn.setAttribute("aria-label", label);
    keypad.append(keyBtn);
  }
  return keypad;
}

function setKeypadOpen({ keypad, toggle }: Calculator, open: boolean) {
  if (!keypad || !toggle) return;
  keypad.hidden = !open;
  toggle.setAttribute("aria-expanded", String(open));
  toggle.classList.toggle("active", open);
}

// Puts the input in a row with the button that opens its keypad.
function addKeypad(input: HTMLInputElement, calculator: Calculator) {
  const row = el("span", "calc-row");
  input.before(row);
  const keypad = keypadFor(input);
  // A visible word (issue #284): "+−×÷" did not say what it does.
  const toggle = withAttributes(button("Calculate", "secondary calc-toggle", () => {
    setKeypadOpen(calculator, !!keypad.hidden);
    if (keypad.hidden) calculate(input);
  }), { "aria-expanded": "false" });
  toggle.title = "Open a keypad with + − × ÷";
  row.append(input, toggle);
  row.after(keypad);
  Object.assign(calculator, { keypad, toggle });
  return keypad;
}

// ---- Fields ----------------------------------------------------------------

/** Makes an input a calculator field; for inputs added later (split rows). */
export function addCalculator(input: HTMLInputElement): void {
  if (calculators.has(input)) return;
  const preview = withAttributes(el("small", "calc-preview muted"), { "aria-live": "polite" });
  const calculator: Calculator = { preview };
  calculators.set(input, calculator);
  if (!input.title) input.title = "You can type a calculation, e.g. 120+35.50*2";

  // Inputs that share a row (± toggle, interest + fees, amount + currency)
  // get their preview under the row.
  const anchor = input.closest(".signed-row, .charges-row, .foreign-row, .split-row") || input;
  (input.dataset.calc === "keypad" ? addKeypad(input, calculator) : anchor).after(preview);

  input.addEventListener("input", () => showPreview(input, preview));
  input.addEventListener("blur", () => calculate(input));
  input.addEventListener("keydown", (ev) => {
    if ((ev.key === "Enter" || ev.key === "=") && isExpression(input.value)) {
      ev.preventDefault();
      calculate(input);
    } else if (ev.key === "=") {
      ev.preventDefault();
    }
  });
}

/** Closes the keypads and clears the previews of a form that is refilled. */
export function resetCalculators(form: HTMLFormElement): void {
  for (const input of form.querySelectorAll<HTMLInputElement>("input[data-calc]")) {
    const calculator = calculators.get(input);
    if (!calculator) continue;
    calculator.preview.textContent = "";
    setKeypadOpen(calculator, false);
  }
}

/** Takes the calculator button away while the input is read-only. */
export function setCalculatorHidden(input: HTMLInputElement, hidden: boolean): void {
  const { toggle, keypad } = calculators.get(input) ?? {};
  if (toggle) toggle.hidden = hidden;
  if (keypad && hidden) keypad.hidden = true;
}

// Before any submit handler (capture phase on document): calculate every
// expression in the form; stop the submit if one cannot be calculated.
document.addEventListener("submit", (ev) => {
  const inputs = [...(ev.target as HTMLFormElement).querySelectorAll<HTMLInputElement>("input[data-calc]")];
  const [firstInvalid] = inputs.filter((input) => !calculate(input));
  if (firstInvalid) {
    ev.preventDefault();
    ev.stopImmediatePropagation();
    firstInvalid.focus();
  }
}, true);

document.addEventListener("DOMContentLoaded", () => {
  document.querySelectorAll<HTMLInputElement>("input[data-calc]").forEach(addCalculator);
});
