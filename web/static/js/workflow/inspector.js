// The side panel: settings of the selected step, where each of its exits
// leads, or a guide when nothing is selected.
import { h, fill } from "../dom.js";
import { TYPES, PORT_LABEL, ROLE_PLURAL, name, node, target, connect, remove, summary, sizeMB } from "./model.js";
import { icon } from "./canvas.js";

export function inspector(ed) {
  const el = h("aside", { class: "wf-inspector card stack", "aria-label": "Step settings" });
  const render = () => {
    const n = ed.sel?.node && node(ed.g, ed.sel.node);
    const e = ed.sel?.edge;
    el.hidden = !n && !e && !ed.help;
    fill(el, h("button", { class: "btn secondary small wf-close", type: "button", "aria-label": "Close panel",
      onclick: () => { ed.help = false; ed.select(null); } }, "×"),
    n ? nodePanel(ed, n) : e ? edgePanel(ed, e) : guide(ed));
  };
  return { el, render };
}

function guide(ed) {
  return [
    h("h2", {}, "How it works"),
    h("p", { class: "small" }, "Every upload follows this flow from left to right. Music is encrypted in the artist's browser, so reviewers open it with a key shared with them when it is uploaded."),
    h("ul", { class: "small wf-help" },
      h("li", {}, "Click a step to change its settings."),
      h("li", {}, "Drag a step to move it. Drag from a dot on its right edge to another step to connect them."),
      h("li", {}, "Click a connection, then press Delete to remove it."),
      h("li", {}, "Add review steps and endings with the buttons above.")),
    h("h3", {}, "Roles in your organization"),
    h("ul", { class: "small wf-help" }, Object.entries(ROLE_PLURAL).map(([r, label]) =>
      h("li", {}, `${label}: ${ed.roleCounts[r] || 0}`))),
    h("a", { class: "small", href: `#/orgs/${ed.orgID}/users` }, "Assign roles on the People page"),
  ];
}

function edgePanel(ed, key) {
  const [from, port] = key.split(":");
  const a = node(ed.g, from), b = node(ed.g, target(ed.g, from, port));
  const fixed = a.type === "upload" || a.type === "encrypt";
  return [
    h("p", { class: "label" }, "Connection"),
    h("h2", {}, `${name(a)} → ${b ? name(b) : "?"}`),
    h("p", { class: "small muted" }, `When "${name(a)}" ${port === "next" ? "is done" : `is ${port}`}, the file goes to "${b ? name(b) : "?"}".`),
    fixed ? h("p", { class: "small muted" }, "This connection is part of every workflow.")
      : h("button", { class: "btn danger small", type: "button", onclick: () => { connect(ed.g, from, port, null); ed.select(null); ed.changed(true); } }, "Remove connection"),
  ];
}

function nodePanel(ed, n) {
  const t = TYPES[n.type];
  const set = (k, v) => { n[k] = v; ed.changed(true); };
  return [
    h("div", { class: `wf-panel-head t-${n.type}` }, icon(n.type), h("p", { class: "label" }, t.title)),
    h("h2", {}, name(n)),
    h("p", { class: "small muted" }, summary(n, ed.opts)),
    !t.fixed && labelField(n, set),
    settings(ed, n, set),
    t.ports.length > 0 && exits(ed, n),
    !t.fixed && h("button", { class: "btn danger small", type: "button", onclick: () => { remove(ed.g, n.id); ed.select(null); ed.changed(true); } }, "Delete this step"),
    t.fixed && h("p", { class: "small muted" }, "Every workflow has this step, so it cannot be deleted."),
  ];
}

function labelField(n, set) {
  return h("label", { class: "field" }, h("span", {}, "Name"),
    h("input", { type: "text", maxlength: 60, value: n.label || "", placeholder: TYPES[n.type].title,
      onchange: (e) => set("label", e.target.value.trim() || undefined) }));
}

function settings(ed, n, set) {
  const o = ed.options;
  switch (n.type) {
    case "upload": return [
      group("Who may upload", o.roles.filter((r) => r !== "bot").map((r) => toggle(ROLE_PLURAL[r], (n.roles || []).includes(r), (on) =>
        set("roles", on ? [...(n.roles || []), r] : n.roles.filter((x) => x !== r))))),
      group("Accepted formats", [
        toggle("Any format", !n.formats?.length, (on) => set("formats", on ? undefined : ["wav", "flac"])),
        n.formats?.length && h("div", { class: "wf-formats" }, o.formats.map((f) => toggle(f.toUpperCase(), n.formats.includes(f), (on) => {
          const next = on ? [...n.formats, f] : n.formats.filter((x) => x !== f);
          set("formats", next.length ? next : undefined);
        }))),
      ], "Checked in the artist's browser before encrypting: the server cannot see inside files."),
      number("Largest file (MB)", n.max_mb, 1, o.max_upload_mb, (v) => set("max_mb", v), `Now ${sizeMB(n.max_mb)}.`),
    ];
    case "encrypt": return group("Chunk size", [h("div", { class: "segmented", role: "group", "aria-label": "Chunk size" },
      o.chunk_sizes_kb.map((kb) => h("button", { type: "button", "aria-pressed": String(n.chunk_kb === kb), onclick: () => set("chunk_kb", kb) },
        kb >= 1024 ? kb / 1024 + " MB" : kb + " KB")))],
      "Smaller chunks start playing sooner; larger chunks upload big files with fewer requests. Encryption is always AES-256-GCM with post-quantum key wrapping.");
    case "store": return [
      number("Keep unfinished uploads (hours)", n.keep_hours, 1, o.max_keep_hours, (v) => set("keep_hours", v), "Uploads that never finish are deleted after this."),
      h("p", { class: "small muted" }, ed.opts.replicate ? "A backup copy of every file is kept (Security policy)." : "No backup copy is kept. Turn it on under Security policy."),
    ];
    case "review": return [
      group("Reviewed by", [h("div", { class: "segmented", role: "group", "aria-label": "Reviewed by" },
        ["editor", "moderator"].map((r) => h("button", { type: "button", "aria-pressed": String(n.role === r), onclick: () => set("role", r) },
          `${ROLE_PLURAL[r]} (${ed.roleCounts[r] || 0})`)))]),
      number("Approvals needed", n.approvals, 1, o.max_approvals, (v) => set("approvals", v),
        "One rejection sends the file down the “Rejected” exit at once, with the reviewer's note."),
    ];
    case "check": return h("p", { class: "small" }, "Bots are coming later. Until then this step lets every file through, so you can already plan where automated checks will go.");
    case "publish": return h("p", { class: "small" }, "Files that reach this ending are ready for listeners.");
    case "returned": return h("p", { class: "small" }, "The artist sees that the file was returned, with the reviewers' notes.");
  }
  return null;
}

// exits lets every connection be set without dragging.
function exits(ed, n) {
  const fixed = n.type === "upload" || n.type === "encrypt";
  const choices = ed.g.nodes.filter((x) => x.id !== n.id && x.type !== "upload");
  return group("Where it goes next", TYPES[n.type].ports.map((p) => h("label", { class: "field" }, h("span", {}, PORT_LABEL[p]),
    h("select", { disabled: fixed, onchange: (e) => { connect(ed.g, n.id, p, e.target.value || null); ed.changed(true); } },
      h("option", { value: "" }, "Not connected"),
      choices.map((x) => h("option", { value: x.id, selected: target(ed.g, n.id, p) === x.id }, name(x)))))));
}

function group(title, children, help) {
  return h("fieldset", { class: "wf-group stack" }, h("legend", {}, title), children, help && h("p", { class: "small muted" }, help));
}

function toggle(label, on, change) {
  return h("label", { class: "check" }, h("input", { type: "checkbox", checked: on, onchange: (e) => change(e.target.checked) }), h("span", {}, label));
}

function number(label, value, min, max, change, help) {
  return h("label", { class: "field" }, h("span", {}, label),
    h("input", { type: "number", min, max, step: 1, value, required: true, onchange: (e) => {
      const v = Math.round(Number(e.target.value));
      if (v >= min && v <= max) change(v); else e.target.value = value;
    } }),
    help && h("span", { class: "small muted" }, help));
}
