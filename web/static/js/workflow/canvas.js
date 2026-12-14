// The flow graph: steps as cards on a dotted plane, exits joined by curved
// connections. Drag a card to move it; drag from an exit dot to another
// step to connect them; click a connection and press Delete to remove it.
// Every step is also reachable by keyboard: Tab to it, arrow keys move it,
// Delete removes it; its connections can be set in the side panel.
import { h, svg } from "../dom.js";
import { TYPES, PORT_LABEL, NODE_W, NODE_H, GRID, name, node, summary, connect, remove, snap } from "./model.js";

const ICONS = {
  upload: "M12 16V4M6 10l6-6 6 6M4 20h16",
  encrypt: "M6 11h12v9H6zM8 11V8a4 4 0 0 1 8 0v3",
  store: "M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3-3.6 3-8 3-8-1.3-8-3zM4 6v12c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3",
  review: "M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12zM12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6z",
  check: "M7 7h10v10H7zM10 3v4M14 3v4M10 17v4M14 17v4M3 10h4M3 14h4M17 10h4M17 14h4",
  publish: "M5 21V4M5 4h11l-2 4 2 4H5",
  returned: "M9 14L4 9l5-5M4 9h10a6 6 0 0 1 0 12h-3",
};

export const icon = (type) => svg("svg", { class: "wf-icon", viewBox: "0 0 24 24", "aria-hidden": "true" }, svg("path", { d: ICONS[type] }));

// Where an exit sits on the right edge of its step, and the entry on the left.
function portY(n, port) {
  const ports = TYPES[n.type].ports;
  if (ports.length < 2) return n.y + NODE_H / 2;
  const top = 40; // below the title
  return n.y + top + ((NODE_H - top) * (ports.indexOf(port) + 1)) / (ports.length + 1);
}
const outPoint = (n, port) => [n.x + NODE_W, portY(n, port)];
const inPoint = (n) => [n.x, n.y + NODE_H / 2];

function curve([x1, y1], [x2, y2]) {
  const c = Math.max(48, Math.abs(x2 - x1) / 2);
  return `M${x1} ${y1} C${x1 + c} ${y1}, ${x2 - c} ${y2}, ${x2} ${y2}`;
}

// A step whose exits are fixed (upload leads to encrypt, encrypt to store).
const lockedPort = (n) => n.type === "upload" || n.type === "encrypt";

export function canvas(ed) {
  const edges = svg("svg", { class: "wf-edges", "aria-hidden": "true" });
  const plane = h("div", { class: "wf-plane" }, edges);
  const sizer = h("div", { class: "wf-sizer" }, plane);
  const scroller = h("div", { class: "wf-canvas", tabindex: "-1" }, sizer);
  const els = new Map();
  let temp = null;
  let zoom = 1;

  // point is where the pointer is on the plane, in unzoomed units.
  const point = (e) => {
    const r = plane.getBoundingClientRect();
    return [(e.clientX - r.left) / zoom, (e.clientY - r.top) / zoom];
  };

  const extent = () => [
    Math.max(...ed.g.nodes.map((n) => n.x + NODE_W), 0) + 60,
    Math.max(...ed.g.nodes.map((n) => n.y + NODE_H), 0) + 60,
  ];

  function size() {
    const [gw, gh] = extent();
    const w = Math.max((scroller.clientWidth || 900) / zoom, gw + 180);
    const hgt = Math.max((scroller.clientHeight || 520) / zoom, gh + 120);
    plane.style.width = w + "px";
    plane.style.height = hgt + "px";
    plane.style.transform = `scale(${zoom})`;
    sizer.style.width = w * zoom + "px";
    sizer.style.height = hgt * zoom + "px";
    edges.setAttribute("width", w);
    edges.setAttribute("height", hgt);
  }

  // setZoom changes the scale, keeping the view's centre in place.
  function setZoom(z) {
    const cx = (scroller.scrollLeft + scroller.clientWidth / 2) / zoom;
    const cy = (scroller.scrollTop + scroller.clientHeight / 2) / zoom;
    zoom = Math.min(1.5, Math.max(0.35, Math.round(z * 100) / 100));
    size();
    scroller.scrollLeft = cx * zoom - scroller.clientWidth / 2;
    scroller.scrollTop = cy * zoom - scroller.clientHeight / 2;
    ed.zoomed?.(zoom);
  }

  // fit scales the whole workflow into view.
  function fit() {
    const [gw, gh] = extent();
    setZoom(Math.max(0.6, Math.min(1, (scroller.clientWidth - 24) / gw, (scroller.clientHeight - 24) / gh)));
    scroller.scrollLeft = 0;
    scroller.scrollTop = 0;
  }

  function drawEdges() {
    const defs = svg("defs", {}, ["next", "approved", "rejected"].map((p) =>
      svg("marker", { id: `wf-arrow-${p}`, viewBox: "0 0 10 10", refX: "9", refY: "5", markerWidth: "7", markerHeight: "7", orient: "auto-start-reverse" },
        svg("path", { d: "M0 0L10 5L0 10z", class: `wf-arrow p-${p}` }))));
    const paths = ed.g.edges.map((e) => {
      const a = node(ed.g, e.from), b = node(ed.g, e.to);
      if (!a || !b) return null;
      const d = curve(outPoint(a, e.port), inPoint(b));
      const key = `${e.from}:${e.port}`;
      const selected = ed.sel?.edge === key;
      return svg("g", { class: `wf-edge p-${e.port}${selected ? " selected" : ""}` },
        svg("path", { d, class: "hit", onpointerdown: (ev) => { ev.stopPropagation(); ed.select({ edge: key }); scroller.focus({ preventScroll: true }); } }),
        svg("path", { d, class: "line", "marker-end": `url(#wf-arrow-${e.port})` }));
    });
    edges.replaceChildren(defs, ...paths.filter(Boolean), ...(temp ? [temp] : []));
  }

  function nodeEl(n) {
    const t = TYPES[n.type];
    const warn = ed.warnFor(n.id);
    const el = h("div", {
      class: `wf-node t-${n.type}${ed.sel?.node === n.id ? " selected" : ""}${ed.problemFor(n.id) ? " has-problem" : ""}`,
      tabindex: "0", role: "button", "data-id": n.id, "aria-pressed": String(ed.sel?.node === n.id),
      "aria-label": `${name(n)}: ${summary(n, ed.opts)}`,
      onpointerdown: (e) => startDrag(e, n, el),
      onkeydown: (e) => nodeKey(e, n),
    },
      h("div", { class: "wf-head" }, icon(n.type), h("span", { class: "wf-title" }, name(n))),
      h("p", { class: "wf-sum" }, summary(n, ed.opts)),
      warn && h("p", { class: "wf-warn" }, "⚠ ", warn),
      n.type !== "upload" && h("span", { class: "wf-in", "aria-hidden": "true" }),
      t.ports.map((p) => h("span", {
        class: `wf-port p-${p}${lockedPort(n) ? " locked" : ""}`, "data-port": p, title: lockedPort(n) ? "This connection is fixed" : `Drag to connect “${PORT_LABEL[p]}”`,
        onpointerdown: lockedPort(n) ? null : (e) => startConnect(e, n, p),
      }, t.ports.length > 1 && h("span", { class: "wf-port-label" }, PORT_LABEL[p]))));
    place(el, n);
    return el;
  }

  function place(el, n) {
    el.style.left = n.x + "px";
    el.style.top = n.y + "px";
    for (const p of el.querySelectorAll(".wf-port")) p.style.top = portY(n, p.dataset.port) - n.y + "px";
  }

  function startDrag(e, n, el) {
    if (e.button !== 0) return;
    e.preventDefault();
    el.focus({ preventScroll: true });
    const [px, py] = point(e);
    const dx = px - n.x, dy = py - n.y;
    let moved = false;
    el.setPointerCapture(e.pointerId);
    const move = (ev) => {
      const [x, y] = point(ev);
      const nx = snap(x - dx), ny = snap(y - dy);
      if (nx === n.x && ny === n.y) return;
      n.x = nx; n.y = ny; moved = true;
      place(el, n);
      el.classList.add("dragging");
      drawEdges();
    };
    const up = () => {
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      el.classList.remove("dragging");
      if (moved) { size(); ed.changed(false); }
      ed.select({ node: n.id });
    };
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerup", up);
  }

  function startConnect(e, n, port) {
    e.preventDefault();
    e.stopPropagation();
    const portEl = e.currentTarget;
    portEl.setPointerCapture(e.pointerId);
    const from = outPoint(n, port);
    temp = svg("path", { class: `wf-temp p-${port}`, d: curve(from, from) });
    drawEdges();
    const move = (ev) => {
      temp.setAttribute("d", curve(from, point(ev)));
      plane.querySelectorAll(".wf-node.drop").forEach((x) => x.classList.remove("drop"));
      dropTarget(ev, n)?.classList.add("drop");
    };
    const up = (ev) => {
      portEl.removeEventListener("pointermove", move);
      portEl.removeEventListener("pointerup", up);
      const t = dropTarget(ev, n);
      temp = null;
      plane.querySelectorAll(".wf-node.drop").forEach((x) => x.classList.remove("drop"));
      if (t) {
        connect(ed.g, n.id, port, t.dataset.id);
        ed.changed(true);
      } else {
        drawEdges();
      }
    };
    portEl.addEventListener("pointermove", move);
    portEl.addEventListener("pointerup", up);
  }

  function dropTarget(ev, from) {
    const el = document.elementFromPoint(ev.clientX, ev.clientY)?.closest(".wf-node");
    if (!el || el.dataset.id === from.id || node(ed.g, el.dataset.id)?.type === "upload") return null;
    return el;
  }

  function nodeKey(e, n) {
    const step = { ArrowLeft: [-GRID, 0], ArrowRight: [GRID, 0], ArrowUp: [0, -GRID], ArrowDown: [0, GRID] }[e.key];
    if (step) {
      e.preventDefault();
      n.x = snap(n.x + step[0]); n.y = snap(n.y + step[1]);
      ed.changed(true);
      ed.select({ node: n.id });
    } else if ((e.key === "Delete" || e.key === "Backspace") && !TYPES[n.type].fixed) {
      e.preventDefault();
      remove(ed.g, n.id);
      ed.select(null);
      ed.changed(true);
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      ed.select({ node: n.id });
    }
  }

  scroller.addEventListener("pointerdown", (e) => { if (e.target === plane || e.target === scroller || e.target === edges) ed.select(null); });
  scroller.addEventListener("keydown", (e) => {
    if ((e.key === "Delete" || e.key === "Backspace") && ed.sel?.edge) {
      const [from, port] = ed.sel.edge.split(":");
      if (lockedPort(node(ed.g, from))) return;
      e.preventDefault();
      connect(ed.g, from, port, null);
      ed.select(null);
      ed.changed(true);
    }
  });

  function render() {
    els.clear();
    const nodes = ed.g.nodes.map((n) => { const el = nodeEl(n); els.set(n.id, el); return el; });
    plane.replaceChildren(edges, ...nodes);
    size();
    drawEdges();
    if (ed.sel?.node) els.get(ed.sel.node)?.focus({ preventScroll: true });
  }

  // reveal scrolls a step into view.
  const reveal = (id) => els.get(id)?.scrollIntoView({ block: "nearest", inline: "nearest", behavior: "smooth" });

  // visibleSpot is where a new step goes: in view, near the top left.
  const visibleSpot = () => [scroller.scrollLeft / zoom + 40, scroller.scrollTop / zoom + 30];

  scroller.addEventListener("wheel", (e) => {
    if (!e.ctrlKey && !e.metaKey) return;
    e.preventDefault();
    setZoom(zoom * (e.deltaY < 0 ? 1.1 : 0.9));
  }, { passive: false });

  return {
    el: scroller, render, reveal, visibleSpot, fit,
    zoomIn: () => setZoom(zoom * 1.2), zoomOut: () => setZoom(zoom / 1.2), zoom: () => zoom,
    focus: () => scroller.focus({ preventScroll: true }),
  };
}
