// Icons drawn with DOM calls: no innerHTML.
import { svgEl } from "./dom";

function icon(className: string, ...shapes: SVGElement[]) {
  const svg = svgEl("svg", { viewBox: "0 0 24 24", "aria-hidden": "true", class: className });
  svg.append(...shapes);
  return svg;
}
const outline = (...paths: string[]) => icon("share-icon", ...paths.map((path) => svgEl("path", { d: path })));

/** A tray with an arrow out. */
export const shareIcon = () => outline("M12 15V3", "M7 8l5-5 5 5", "M5 12v7a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-7");
export const pencilIcon = () => outline("M16.5 3.5l4 4L8 20H4v-4z");
export const checkIcon = () => outline("M4 12.5l5.5 5.5L20 6.5");
export const dotsIcon = () => icon("row-menu-icon", ...[5, 12, 19].map((x) => svgEl("circle", { cx: x, cy: 12, r: 1.9 })));
