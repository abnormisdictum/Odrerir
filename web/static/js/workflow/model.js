// The upload workflow as data: steps (nodes) joined by exits (edges). These
// functions mirror the server's checks so the editor can explain problems
// as they happen; the server checks again when the workflow is saved.

export const TYPES = {
  upload: { title: "Upload", fixed: true, ports: ["next"] },
  encrypt: { title: "Encrypt and split", fixed: true, ports: ["next"] },
  store: { title: "Store", fixed: true, ports: ["next"] },
  review: { title: "Review", ports: ["approved", "rejected"] },
  check: { title: "Automated check", ports: ["next"] },
  publish: { title: "Published", ports: [], end: true },
  returned: { title: "Returned to artist", ports: [], end: true },
};

export const PORT_LABEL = { next: "Next", approved: "Approved", rejected: "Rejected" };
export const ROLE_PLURAL = { artist: "Artists", editor: "Editors", moderator: "Moderators", listener: "Listeners", bot: "Bots" };

export const NODE_W = 184;
export const NODE_H = 96;
export const GRID = 20;

export const clone = (g) => JSON.parse(JSON.stringify(g));
export const name = (n) => n.label || TYPES[n.type].title;
export const node = (g, id) => g.nodes.find((n) => n.id === id);
export const target = (g, from, port) => g.edges.find((e) => e.from === from && e.port === port)?.to ?? null;

// newNode makes a step with sensible settings and an id not yet used.
export function newNode(g, type, x, y) {
  let i = 1;
  while (node(g, `${type}-${i}`)) i++;
  const n = { id: `${type}-${i}`, type, x: snap(x), y: snap(y) };
  if (type === "review") Object.assign(n, { role: "editor", approvals: 1 });
  return n;
}

export const snap = (v) => Math.max(0, Math.min(8000, Math.round(v / GRID) * GRID));

// connect points a step's exit at another step, replacing what it pointed at.
export function connect(g, from, port, to) {
  g.edges = g.edges.filter((e) => !(e.from === from && e.port === port));
  if (to) g.edges.push({ from, port, to });
}

// remove deletes a step and every connection to or from it.
export function remove(g, id) {
  g.nodes = g.nodes.filter((n) => n.id !== id);
  g.edges = g.edges.filter((e) => e.from !== id && e.to !== id);
}

// summary is the one-line description shown on a step.
export function summary(n, opts) {
  switch (n.type) {
    case "upload": {
      const who = (n.roles || []).map((r) => ROLE_PLURAL[r]).join(", ") || "Nobody";
      const fmt = n.formats?.length ? n.formats.map((f) => f.toUpperCase()).join(", ") : "Any format";
      return `${who} · ${fmt} · up to ${sizeMB(n.max_mb)}`;
    }
    case "encrypt": return `${n.chunk_kb >= 1024 ? n.chunk_kb / 1024 + " MB" : n.chunk_kb + " KB"} chunks · AES-256-GCM`;
    case "store": return `Unfinished uploads kept ${n.keep_hours} h${opts?.replicate ? " · backup copy" : ""}`;
    case "review": return `${ROLE_PLURAL[n.role]} · ${n.approvals} approval${n.approvals === 1 ? "" : "s"}`;
    case "check": return "Runs a bot. Coming later: passes every file for now.";
    case "publish": return "Ready for listeners.";
    case "returned": return "The artist sees the reviewers' notes.";
  }
  return "";
}

export function sizeMB(mb) {
  return mb >= 1024 ? `${+(mb / 1024).toFixed(1)} GB` : `${mb} MB`;
}

// problems lists what stops the workflow from being saved, each with the
// step it is about. warnings are things that work but need attention.
export function problems(g) {
  const out = [];
  const add = (msg, id) => out.push({ msg, id });
  const count = (t) => g.nodes.filter((n) => n.type === t).length;
  for (const t of ["upload", "encrypt", "store"]) if (count(t) !== 1) add(`The workflow needs exactly one "${TYPES[t].title}" step.`);
  if (!count("publish")) add('Add a "Published" ending.');
  for (const n of g.nodes) {
    for (const p of TYPES[n.type].ports) {
      if (!target(g, n.id, p)) add(`Connect the "${PORT_LABEL[p]}" exit of "${name(n)}".`, n.id);
    }
    if (n.type === "upload" && !n.roles?.length) add("Choose who may upload.", n.id);
  }
  const reach = reachable(g);
  for (const n of g.nodes) if (!reach.has(n.id)) add(`"${name(n)}" cannot be reached from the upload.`, n.id);
  const loop = findLoop(g);
  if (loop) add("The workflow has a loop: every path must reach an ending.", loop);
  return out;
}

export function warnings(g, roleCounts) {
  const out = [];
  for (const n of g.nodes) {
    if (n.type === "review" && !roleCounts[n.role]) out.push({ msg: `Nobody has the ${n.role} role yet, so "${name(n)}" would wait forever. Give someone the role on the People page.`, id: n.id });
    if (n.type === "review" && roleCounts[n.role] < n.approvals) out.push({ msg: `"${name(n)}" needs ${n.approvals} approvals but only ${roleCounts[n.role]} people have the ${n.role} role.`, id: n.id });
  }
  const up = g.nodes.find((n) => n.type === "upload");
  if (up && !(up.roles || []).some((r) => roleCounts[r])) out.push({ msg: "Nobody holds a role that may upload yet.", id: up.id });
  return out;
}

function reachable(g) {
  const start = g.nodes.find((n) => n.type === "upload");
  const seen = new Set();
  const walk = (id) => {
    if (seen.has(id)) return;
    seen.add(id);
    g.edges.filter((e) => e.from === id).forEach((e) => walk(e.to));
  };
  if (start) walk(start.id);
  return seen;
}

// findLoop returns a step on a loop, or null.
function findLoop(g) {
  const state = new Map();
  const visit = (id) => {
    if (state.get(id) === 1) return id;
    if (state.get(id) === 2) return null;
    state.set(id, 1);
    for (const e of g.edges.filter((x) => x.from === id)) {
      const hit = visit(e.to);
      if (hit) return hit;
    }
    state.set(id, 2);
    return null;
  };
  for (const n of g.nodes) {
    const hit = visit(n.id);
    if (hit) return hit;
  }
  return null;
}

// tidy lays steps out in columns by their distance from the upload, with
// the "approved" path kept on top.
export function tidy(g) {
  const depth = new Map();
  const start = g.nodes.find((n) => n.type === "upload");
  const order = [];
  const walk = (id, d, guard) => {
    if (guard.has(id)) return;
    if ((depth.get(id) ?? -1) < d) depth.set(id, d);
    if (!order.includes(id)) order.push(id);
    const next = new Set(guard).add(id);
    for (const p of TYPES[node(g, id).type].ports) {
      const t = target(g, id, p);
      if (t) walk(t, d + 1, next);
    }
  };
  if (start) walk(start.id, 0, new Set());
  const columns = new Map();
  for (const n of g.nodes) {
    const d = depth.get(n.id) ?? 0;
    const col = TYPES[n.type].end ? Math.max(...depth.values(), 0) : d;
    if (!columns.has(col)) columns.set(col, []);
    columns.get(col).push(n);
  }
  for (const [col, list] of columns) {
    list.sort((a, b) => (TYPES[a.type].end && TYPES[b.type].end ? (a.type === "publish" ? -1 : 1) : order.indexOf(a.id) - order.indexOf(b.id)));
    list.forEach((n, i) => { n.x = 40 + col * (NODE_W + 48); n.y = 40 + i * (NODE_H + 48); });
  }
}
