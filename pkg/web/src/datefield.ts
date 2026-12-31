// Date fields of the filters shown as "DD MMM YYYY" whatever the browser's
// locale (issue #331), like the transaction form's (issue #163): the native
// input stays for the picker and the keyboard, under a formatted label
// (.picker-field in style.css).
import { $input } from "./dom";
import { App } from "./router";

function enhance(input: HTMLInputElement) {
  const field = document.createElement("span");
  field.className = "picker-field date-filter";
  const text = document.createElement("span");
  text.className = "picker-text";
  text.setAttribute("aria-hidden", "true");
  input.replaceWith(field);
  field.append(input, text);

  const native = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!;
  const show = () => {
    const v: string = native.get!.call(input);
    text.textContent = v ? App.fmtDay(v) : "";
    field.classList.toggle("has-value", !!v);
  };
  // The pages set .value from the URL and the presets, which fires no event.
  Object.defineProperty(input, "value", {
    configurable: true,
    get: () => native.get!.call(input),
    set: (v: string) => { native.set!.call(input, v); show(); },
  });
  input.addEventListener("input", show);
  input.addEventListener("change", show);
  show();
}

for (const page of ["filter", "bd", "r", "rb", "rm"]) {
  enhance($input(`#${page}-from`));
  enhance($input(`#${page}-to`));
}
enhance($input("#confirm-date"));
