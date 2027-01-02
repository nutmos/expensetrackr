// Date fields shown as "DD MMM YYYY" whatever the browser's locale (issue
// #331), like the transaction form's (issue #163): the native input stays for
// the picker and the keyboard, under a formatted label (.picker-field in
// style.css).
import { fmtDay } from "../lib/dates";
import { $input, el, watchValue, withAttributes } from "../lib/dom";

function addDateField(input: HTMLInputElement) {
  const field = el("span", "picker-field date-filter");
  const text = withAttributes(el("span", "picker-text"), { "aria-hidden": "true" });
  input.replaceWith(field);
  field.append(input, text);
  const show = () => {
    text.textContent = input.value ? fmtDay(input.value) : "";
    field.classList.toggle("has-value", !!input.value);
  };
  watchValue(input, show); // the pages set it from the URL and the presets
  input.addEventListener("input", show);
  input.addEventListener("change", show);
  show();
}

for (const page of ["filter", "bd", "r", "rb", "rm"]) {
  addDateField($input(`#${page}-from`));
  addDateField($input(`#${page}-to`));
}
addDateField($input("#confirm-date"));
