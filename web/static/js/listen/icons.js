// Player icons, drawn as inline SVG (24 x 24).
import { svg } from "../dom.js";

const PATHS = {
  play: "M8 5.5v13a1 1 0 0 0 1.5.86l10.4-6.5a1 1 0 0 0 0-1.72L9.5 4.64A1 1 0 0 0 8 5.5z",
  pause: "M7 5h3.5v14H7zM13.5 5H17v14h-3.5z",
  next: "M6 6.2v11.6a.8.8 0 0 0 1.25.66L15.5 12.7V18h2V6h-2v5.3L7.25 5.54A.8.8 0 0 0 6 6.2z",
  prev: "M18 6.2v11.6a.8.8 0 0 1-1.25.66L8.5 12.7V18h-2V6h2v5.3l8.25-5.76A.8.8 0 0 1 18 6.2z",
  volume: "M4 9.5v5h3.5L12 19V5L7.5 9.5H4zm12.5 2.5a4.5 4.5 0 0 0-2.5-4v8a4.5 4.5 0 0 0 2.5-4z",
  mute: "M4 9.5v5h3.5L12 19V5L7.5 9.5H4zm11.3-.9-1.4 1.4L15.9 12l-2 2 1.4 1.4 2-2 2 2 1.4-1.4-2-2 2-2-1.4-1.4-2 2z",
  home: "M12 3.2 3 10.5V21h6.5v-6h5v6H21V10.5z",
  search: "M10.5 3a7.5 7.5 0 0 1 5.96 12.06l4.24 4.24-1.4 1.4-4.24-4.24A7.5 7.5 0 1 1 10.5 3zm0 2a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11z",
  library: "M4 3h2v18H4zM8.5 3h2v18h-2zM13.4 4.2l1.9-.6 5.4 16.6-1.9.6z",
};

export function icon(name, size = 24) {
  return svg("svg", { viewBox: "0 0 24 24", width: size, height: size, "aria-hidden": "true", class: "icon" },
    svg("path", { d: PATHS[name], fill: "currentColor" }));
}
