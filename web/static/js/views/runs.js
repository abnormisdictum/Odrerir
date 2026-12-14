// Workflow runs: a trace of every upload's way through the organization's
// workflow, with each step's result and reason, and reruns once a problem
// is fixed.
import { h, toast, date } from "../dom.js";
import { get, post } from "../api.js";
import { icon } from "../workflow/canvas.js";

export const STATUS = {
  running: ["Running", ""],
  waiting: ["Waiting", ""],
  published: ["Published", "ok"],
  returned: ["Returned", "off"],
  failed: ["Failed", "off"],
};
const STEP = { passed: ["✓", "Passed"], failed: ["✕", "Failed"], waiting: ["◷", "Waiting"], running: ["…", "Running"] };

export const statusBadge = (s) => h("span", { class: `badge ${STATUS[s]?.[1] || ""}` }, STATUS[s]?.[0] || s);

// timeline shows a run's steps in order.
export function timeline(run) {
  return h("ol", { class: "timeline" }, run.steps.map((s) => h("li", { class: `tl-step s-${s.status} t-${s.node_type}` },
    h("span", { class: "tl-dot", title: STEP[s.status]?.[1] }, STEP[s.status]?.[0]),
    h("div", { class: "tl-body" },
      h("div", { class: "tl-head" },
        ["upload", "encrypt", "store", "review", "check", "publish", "returned"].includes(s.node_type) && icon(s.node_type),
        h("strong", {}, s.node_name), h("span", { class: `tl-status s-${s.status}` }, STEP[s.status]?.[1] || s.status)),
      s.reason && h("p", { class: "tl-reason" }, s.reason),
      h("p", { class: "small muted" }, [s.actor_name, date(s.finished_at || s.started_at)].filter(Boolean).join(" · "))))));
}

// needsUpload is true when only the artist can fix a run, by uploading
// the file again: the file is gone, or the upload itself failed.
export const needsUpload = (r) => !r.file_id ||
  r.steps.some((s) => s.status === "failed" && ["upload", "encrypt", "store"].includes(s.node_type));

const shortID = (id) => (id ? id.slice(0, 8) : "deleted");

export async function page(orgID) {
  const body = h("div", { class: "stack" });
  let filter = "";
  const render = async () => {
    const q = filter ? `?status=${filter}` : "";
    const res = await get(`/orgs/${orgID}/runs${q}`);
    const total = Object.values(res.counts).reduce((a, b) => a + b, 0);
    const chip = (id, label, n) => h("button", { type: "button", class: "chip", "aria-pressed": String(filter === id),
      onclick: () => { filter = id; render(); } }, `${label} (${n})`);
    body.replaceChildren(
      h("div", { class: "chips", role: "group", "aria-label": "Show" },
        chip("", "All", total), Object.entries(STATUS).map(([id, [label]]) => chip(id, label, res.counts[id] || 0))),
      res.runs.length
        ? h("div", { class: "stack runs" }, res.runs.map((r) => runCard(orgID, r, res.can_rerun, render)))
        : h("section", { class: "card" }, h("p", { class: "muted" }, "No runs here yet.")));
  };
  await render();
  return [h("h1", {}, "Workflow runs"),
    h("p", { class: "muted" }, "Every upload's way through your workflow: each step, whether it passed, and why. Music stays encrypted, so files are shown by their uploader and id."),
    body];
}

function runCard(orgID, r, canRerun, render) {
  const last = r.steps[r.steps.length - 1];
  const artist = r.status === "failed" && needsUpload(r);
  const rerunnable = canRerun && r.latest && (r.status === "failed" || r.status === "returned") && !artist;
  const rerun = (from) => async (e) => {
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      await post(`/orgs/${orgID}/runs/${r.id}/rerun`, { from });
      toast("Rerun started.");
      await render();
    } catch (x) { toast(x.message); btn.disabled = false; }
  };
  return h("details", { class: "card run", open: (r.status === "failed" || r.status === "returned") && r.latest },
    h("summary", { class: "run-sum" },
      statusBadge(r.status), artist && h("span", { class: "badge off" }, "Needs a new upload"),
      h("span", { class: "run-title" }, h("strong", {}, `File ${shortID(r.file_id)}`), ` by ${r.owner_name || "a deleted account"}`),
      h("span", { class: "small muted" }, `Attempt ${r.attempt} · workflow v${r.workflow_version} · ${date(r.started_at)}`),
      last && h("span", { class: "small run-at" }, `at ${last.node_name}`)),
    h("div", { class: "stack" },
      timeline(r),
      artist && h("p", { class: "small muted" }, "Only the artist can fix this, by uploading the file again. It can't be rerun."),
      !r.latest && h("p", { class: "small muted" }, "This file was run again later; see its newer attempt."),
      rerunnable && h("div", { class: "row" },
        h("button", { class: "btn small", type: "button", onclick: rerun("step") }, "Rerun from the failed step"),
        h("button", { class: "btn secondary small", type: "button", onclick: rerun("start") }, "Rerun from the start with the current workflow"),
        h("span", { class: "small muted" }, "Fix the problem first, for example by giving someone a role."))));
}
