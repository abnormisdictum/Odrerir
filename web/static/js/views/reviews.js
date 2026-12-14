// Reviews: files waiting for the signed-in editor or moderator. Each file
// is opened in this browser with the key its uploader shared with the
// reviewer; the server never sees the music.
import { h, toast, date } from "../dom.js";
import { get, post } from "../api.js";
import * as keys from "../crypto/keys.js";
import * as files from "../crypto/files.js";
import { keyCard, unlockCard } from "./files.js";

export async function page() {
  const body = h("div", { class: "stack" });
  const render = async () => body.replaceChildren(...(await content(render)));
  await render();
  return [h("h1", {}, "Reviews"),
    h("p", { class: "muted" }, "Uploads waiting for you. Listen, then approve them or send them back to the artist with a note."), body];
}

async function content(render) {
  if (!keys.isUnlocked()) {
    const saved = await keys.remote();
    if (!saved) {
      return [h("p", { class: "card" }, "Set up your encryption key first. Artists can only share new uploads with reviewers who have one."), keyCard(render)];
    }
    return [unlockCard(render)];
  }
  const { files: list } = await get("/reviews");
  if (!list.length) return [h("section", { class: "card" }, h("p", { class: "muted" }, "Nothing is waiting for you. New uploads appear here when they reach a step you review."))];
  return Promise.all(list.map((f) => reviewCard(f, render)));
}

async function reviewCard(f, render) {
  let meta;
  try {
    meta = await files.reviewDetails(f);
  } catch (e) {
    return h("section", { class: "card stack" }, h("h2", {}, "A file that cannot be opened"), h("p", { class: "error" }, e.message));
  }
  const player = h("div", {});
  const bar = h("progress", { max: 1, value: 0, hidden: true });
  const note = h("textarea", { name: "note", maxlength: 2000, rows: 3, placeholder: "A note for the artist (needed to reject)" });
  const fetchBlob = async () => {
    bar.hidden = false;
    try { return await files.downloadForReview(f, (d, t) => { bar.value = d / t; }); } finally { bar.hidden = true; }
  };
  const decide = (decision) => async (e) => {
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      await post(`/reviews/${f.id}`, { decision, note: note.value });
      toast(decision === "approved" ? `Approved ${meta.name}.` : `Sent ${meta.name} back to the artist.`);
      await render();
    } catch (x) {
      toast(x.message);
      btn.disabled = false;
    }
  };
  return h("section", { class: "card stack review-card" },
    h("div", { class: "row between" },
      h("div", {}, h("h2", {}, meta.name), h("p", { class: "small muted" }, `By ${f.owner_name} · uploaded ${date(f.finished_at)}`)),
      h("span", { class: "badge" }, `${f.stage_name} · ${f.approvals} of ${f.approvals_needed} approvals`)),
    h("div", { class: "row" },
      h("button", { class: "btn secondary small", type: "button", onclick: async () => {
        const url = URL.createObjectURL(await fetchBlob());
        const audio = h("audio", { controls: true, src: url, autoplay: true });
        audio.addEventListener("emptied", () => URL.revokeObjectURL(url), { once: true });
        player.replaceChildren(audio);
      } }, "Listen"),
      h("button", { class: "btn secondary small", type: "button", onclick: async () => {
        const url = URL.createObjectURL(await fetchBlob());
        h("a", { href: url, download: meta.name }).click();
        setTimeout(() => URL.revokeObjectURL(url), 60_000);
      } }, "Download")),
    bar, player,
    h("label", { class: "field" }, h("span", {}, "Note"), note),
    h("div", { class: "row" },
      h("button", { class: "btn", type: "button", onclick: decide("approved") }, "Approve"),
      h("button", { class: "btn danger", type: "button", onclick: decide("rejected") }, "Reject")));
}
