// The upload workflow editor for an organization's admins: a flow graph of
// the steps every upload goes through, with a settings panel beside it.
import { h, fill, toast } from "../dom.js";
import { get, put } from "../api.js";
import { clone, problems, warnings, newNode, tidy, node } from "../workflow/model.js";
import { canvas } from "../workflow/canvas.js";
import { inspector } from "../workflow/inspector.js";

const ADD = [
  ["review", "Review"],
  ["check", "Automated check"],
  ["publish", "Published"],
  ["returned", "Returned"],
];

export async function page(base, org) {
  const [wf, info] = await Promise.all([get(base + "/workflow"), get(base)]);
  const ed = {
    g: clone(wf.graph), version: wf.version, options: wf.options, roleCounts: wf.role_counts, orgID: org.id,
    opts: { replicate: info.org.replicate || info.replicate_by_system },
    sel: null, dirty: false, history: [],
  };
  let snapshot = JSON.stringify(ed.g);

  const status = h("div", { class: "wf-status", role: "status", "aria-live": "polite" });
  const saveBtn = h("button", { class: "btn", type: "button", onclick: save }, "Save workflow");
  const undoBtn = h("button", { class: "btn secondary small", type: "button", onclick: undo, title: "Undo (Ctrl+Z)" }, "Undo");
  const version = h("span", { class: "small muted" });
  const zoomLabel = h("span", { class: "small muted wf-zoom-label", "aria-live": "polite" }, "100%");
  ed.zoomed = (z) => { zoomLabel.textContent = `${Math.round(z * 100)}%`; };
  const view = canvas(ed);
  const panel = inspector(ed);

  ed.problemFor = (id) => problems(ed.g).some((p) => p.id === id);
  ed.warnFor = (id) => warnings(ed.g, ed.roleCounts).find((w) => w.id === id)?.msg.split(".")[0];
  ed.select = (sel) => { ed.sel = sel; refresh(); };
  ed.changed = () => {
    const now = JSON.stringify(ed.g);
    if (now === snapshot) return refresh();
    ed.history.push(snapshot);
    if (ed.history.length > 100) ed.history.shift();
    snapshot = now;
    ed.dirty = true;
    refresh();
  };

  function refresh() {
    if (ed.sel?.node && !node(ed.g, ed.sel.node)) ed.sel = null;
    view.render();
    panel.render();
    renderStatus();
  }

  function renderStatus() {
    const errs = problems(ed.g);
    const warns = warnings(ed.g, ed.roleCounts);
    saveBtn.disabled = !ed.dirty || errs.length > 0;
    undoBtn.disabled = ed.history.length === 0;
    version.textContent = ed.version ? `Version ${ed.version}${ed.dirty ? " · unsaved changes" : ""}` : `Default workflow${ed.dirty ? " · unsaved changes" : ""}`;
    const item = (p, cls) => h("li", { class: cls }, p.id
      ? h("button", { type: "button", class: "linkish", onclick: () => { ed.select({ node: p.id }); view.reveal(p.id); } }, p.msg)
      : p.msg);
    fill(status, errs.length || warns.length
      ? h("ul", { class: "wf-issues" }, errs.map((p) => item(p, "bad")), warns.map((p) => item(p, "warn")))
      : h("p", { class: "wf-ok" }, ed.dirty ? "Looks good. Save to use it for new uploads." : "Every path ends, every exit is connected."));
  }

  function add(type) {
    const [x, y] = view.visibleSpot();
    let n = newNode(ed.g, type, x, y);
    while (ed.g.nodes.some((m) => Math.abs(m.x - n.x) < 60 && Math.abs(m.y - n.y) < 60)) { n.y += 40; n.x += 40; }
    ed.g.nodes.push(n);
    ed.sel = { node: n.id };
    ed.changed();
    view.reveal(n.id);
  }

  function undo() {
    if (!ed.history.length) return;
    snapshot = ed.history.pop();
    ed.g = JSON.parse(snapshot);
    ed.dirty = true;
    refresh();
  }

  async function save() {
    saveBtn.disabled = true;
    try {
      const res = await put(base + "/workflow", { graph: ed.g, base_version: ed.version });
      ed.version = res.version;
      ed.dirty = false;
      toast(`Saved as version ${res.version}. New uploads follow it; files already uploaded keep the workflow they started with.`);
    } catch (e) {
      toast(e.message);
    }
    renderStatus();
  }

  const page = h("div", { class: "wf-page stack", onkeydown: (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "z" && !e.target.matches("input, textarea, select")) { e.preventDefault(); undo(); }
  } },
    h("div", { class: "row between" },
      h("div", {}, h("h1", {}, "Upload workflow"),
        h("p", { class: "muted" }, "What happens to every file your artists upload, from their browser to your listeners.")),
      h("div", { class: "row" }, version,
        h("button", { class: "btn secondary", type: "button", onclick: () => {
          if (!confirm("Replace this workflow with the default one? Nothing changes until you save.")) return;
          ed.g = clone(ed.options.default); ed.sel = null; ed.changed();
        } }, "Reset to default"),
        saveBtn)),
    h("div", { class: "wf-toolbar row", role: "toolbar", "aria-label": "Workflow tools" },
      h("span", { class: "label" }, "Add a step"),
      ADD.map(([type, label]) => h("button", { class: `btn secondary small wf-add t-${type}`, type: "button", onclick: () => add(type) }, "+ ", label)),
      h("span", { class: "spacer" }),
      h("div", { class: "wf-zoom", role: "group", "aria-label": "Zoom" },
        h("button", { class: "btn secondary small", type: "button", "aria-label": "Zoom out", onclick: () => view.zoomOut() }, "−"),
        zoomLabel,
        h("button", { class: "btn secondary small", type: "button", "aria-label": "Zoom in", onclick: () => view.zoomIn() }, "+"),
        h("button", { class: "btn secondary small", type: "button", onclick: () => view.fit() }, "Fit")),
      undoBtn,
      h("button", { class: "btn secondary small", type: "button", onclick: () => { tidy(ed.g); ed.changed(); view.fit(); } }, "Tidy up"),
      h("button", { class: "btn secondary small", type: "button", "aria-pressed": "false", onclick: (e) => {
        ed.help = !ed.help; ed.sel = null; e.currentTarget.setAttribute("aria-pressed", String(ed.help)); refresh();
      } }, "How it works")),
    status,
    h("div", { class: "wf-editor" }, view.el, panel.el));

  window.addEventListener("beforeunload", (e) => { if (ed.dirty && document.contains(page)) e.preventDefault(); });
  refresh();
  requestAnimationFrame(() => { refresh(); view.fit(); });
  return page;
}
