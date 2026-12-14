// Theme (system, light, dark) and accent colour.
export const THEMES = [["system", "System"], ["light", "Light"], ["dark", "Dark"]];

export const ACCENTS = [
  ["mead", "Mead"], ["fjord", "Fjord"], ["red", "Red"], ["rose", "Rose"], ["pink", "Pink"],
  ["fuchsia", "Fuchsia"], ["purple", "Purple"], ["violet", "Violet"], ["indigo", "Indigo"], ["blue", "Blue"],
  ["sky", "Sky"], ["cyan", "Cyan"], ["teal", "Teal"], ["emerald", "Emerald"], ["green", "Green"],
  ["lime", "Lime"], ["yellow", "Yellow"], ["orange", "Orange"], ["brown", "Brown"], ["slate", "Slate"],
];

// apply sets the theme and accent on the page and remembers them on this
// device, so the sign-in page looks right before anyone signs in.
export function apply(theme, accent) {
  const d = document.documentElement;
  if (theme === "light" || theme === "dark") d.setAttribute("data-theme", theme);
  else d.removeAttribute("data-theme");
  d.setAttribute("data-accent", accent || "mead");
  try {
    localStorage.setItem("odrerir.theme", theme || "system");
    localStorage.setItem("odrerir.accent", accent || "mead");
  } catch { /* storage blocked */ }
}
