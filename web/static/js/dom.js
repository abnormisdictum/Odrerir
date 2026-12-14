// Small DOM helpers. The interface is built only with createElement and
// text nodes, never from HTML strings, so data cannot become markup.

// h("button", {class: "btn", onclick: fn}, "Save") builds an element.
export function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "value" || k === "checked") el[k] = v;
    else el.setAttribute(k, v === true ? "" : String(v));
  }
  append(el, children);
  return el;
}

function append(el, children) {
  for (const c of children.flat(Infinity)) {
    if (c === undefined || c === null || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

// mount replaces the contents of the app root.
export function mount(...children) {
  const root = document.getElementById("app");
  root.replaceChildren();
  append(root, children);
  const first = root.querySelector("h1");
  if (first) document.title = first.textContent + " · Odrerir";
}

let toastTimer;
// toast shows a short message at the bottom of the screen.
export function toast(msg) {
  const t = document.getElementById("toast");
  t.textContent = msg;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.textContent = ""; }, 4000);
}

// field makes a labelled input.
export function field(label, attrs) {
  return h("label", { class: "field" }, h("span", {}, label), h("input", { type: "text", ...attrs }));
}

// form wraps inputs and a submit button. onSubmit gets the FormData as an
// object and the error element; the button is disabled while it runs.
export function form(children, submitLabel, onSubmit, opts = {}) {
  const err = h("p", { class: "error", role: "alert" });
  const btn = h("button", { class: "btn" + (opts.block ? " block" : ""), type: "submit" }, submitLabel);
  const f = h("form", {
    class: "stack",
    onsubmit: async (e) => {
      e.preventDefault();
      err.textContent = "";
      btn.disabled = true;
      try {
        await onSubmit(Object.fromEntries(new FormData(f)), err, f);
      } catch (x) {
        err.textContent = x.message;
      } finally {
        btn.disabled = false;
      }
    },
  }, children, err, h("div", { class: "row" }, btn, opts.extra));
  return f;
}

// copyBox shows a value with a copy button (for one-time links).
export function copyBox(value) {
  const input = h("input", { type: "text", readonly: true, value });
  return h("div", { class: "copybox" }, input,
    h("button", { class: "btn secondary small", type: "button", onclick: async () => {
      try { await navigator.clipboard.writeText(value); toast("Copied."); }
      catch { input.select(); }
    } }, "Copy"));
}

export function date(s) {
  return new Date(s).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}
