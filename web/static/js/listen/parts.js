// Building blocks of the listening pages: covers, avatars, track rows,
// cards and follow buttons.
import { h, toast } from "../dom.js";
import { post, put, del } from "../api.js";
import { fmt } from "../money.js";
import { icon } from "../icons.js";
import { prepare } from "./player.js";

// hue turns an id into a stable colour, so each track and person keeps
// the same look without any images.
function hue(id) {
  let n = 0;
  for (const c of id) n = (n * 31 + c.charCodeAt(0)) >>> 0;
  return n % 360;
}

// Inline style attributes are blocked by the security policy; setting a
// property through the DOM is allowed.
function tinted(el, id) {
  el.style.setProperty("--hue", String(hue(id)));
  return el;
}

// cover is a track's artwork: a gradient from its id. size: small, medium, large.
export function cover(id, size = "medium") {
  return tinted(h("div", { class: `cover ${size}`, "aria-hidden": "true" }, h("span", { class: "cover-ring" })), id);
}

export const personName = (p) => p.name || "Unnamed member";

function initials(name) {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  return ((parts[0]?.[0] || "?") + (parts.length > 1 ? parts[parts.length - 1][0] : "")).toUpperCase();
}

// avatar is a round picture of a person, from their initials.
export function avatar(p, size = "medium") {
  return tinted(h("div", { class: `avatar ${size}`, "aria-hidden": "true" }, initials(personName(p))), p.id);
}

// followButton follows or unfollows a person; onChange(following) after.
export function followButton(p, onChange = () => {}) {
  if (p.is_me) return null;
  let following = p.i_follow;
  const btn = h("button", { class: "btn secondary small follow", type: "button" });
  const show = () => {
    btn.textContent = following ? "Following" : "Follow";
    btn.setAttribute("aria-pressed", String(following));
  };
  btn.addEventListener("click", async () => {
    btn.disabled = true;
    try {
      if (following) await del(`/people/${p.id}/follow`); else await put(`/people/${p.id}/follow`, {});
      following = !following;
      show();
      onChange(following);
    } catch (e) { toast(e.message); } finally { btn.disabled = false; }
  });
  show();
  return btn;
}

// buyButton starts a purchase on the artist's payment provider's page.
export function buyButton(l, label = `Buy · ${fmt(l.total, l.currency)}`) {
  return h("button", { class: "btn small", type: "button", onclick: async (e) => {
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      const out = await post("/me/orders", { file_id: l.file_id });
      location.assign(out.redirect_url); // the provider's own checkout page
    } catch (x) { toast(x.message); btn.disabled = false; }
  } }, label);
}

const artistLink = (id, name) => id ? h("a", { class: "sub", href: `#/people/${id}` }, name) : h("span", { class: "sub" }, name);

// playButton is the round play button on rows and cards.
// Hovering or focusing it opens the track's key ahead of the click, so
// playback starts at once.
export function playButton(label, onclick, fileID) {
  const warm = () => fileID && prepare(fileID).catch(() => {});
  return h("button", { class: "icon-btn play-round", type: "button", "aria-label": label, title: label, onclick, onpointerenter: warm, onfocus: warm }, icon("play_arrow", 20, true));
}

// trackRow is one line of a track list. opts.play() plays it (owned and
// ready); otherwise opts.action is shown (a buy button or a note).
export function trackRow(n, t, opts = {}) {
  const row = h("li", { class: "track-row", "data-file": t.file_id },
    h("span", { class: "num" }, n),
    opts.play ? playButton(`Play ${t.title}`, opts.play, t.file_id) : h("span", { class: "play-spacer" }),
    cover(t.file_id, "small"),
    h("div", { class: "track-text" }, h("span", { class: "title" }, t.title), artistLink(t.artist_id, t.artist_name)),
    h("div", { class: "track-action" }, opts.action));
  if (opts.play) row.addEventListener("dblclick", opts.play);
  return row;
}

// trackCard is a tile in a row of cards (home page).
export function trackCard(t, opts = {}) {
  return h("div", { class: "tile" },
    h("div", { class: "tile-art" }, cover(t.file_id, "large"), opts.play && playButton(`Play ${t.title}`, opts.play, t.file_id)),
    h("p", { class: "title" }, t.title),
    artistLink(t.artist_id, t.artist_name),
    opts.action && h("div", { class: "tile-action" }, opts.action));
}

// personCard is a round tile for an artist or listener.
export function personCard(p) {
  return h("a", { class: "tile person", href: `#/people/${p.id}` },
    avatar(p, "large"),
    h("p", { class: "title" }, personName(p)),
    h("span", { class: "sub" }, p.is_artist ? "Artist" : "Listener"));
}

// shelf is a titled, horizontally scrolling row of tiles.
export function shelf(title, tiles, more) {
  if (!tiles.length) return null;
  return h("section", { class: "shelf" },
    h("div", { class: "shelf-head" }, h("h2", {}, title), more),
    h("div", { class: "shelf-row" }, tiles));
}

// highlight marks the playing track in a list (by data-file).
export function highlight(list, now) {
  for (const row of list.querySelectorAll("[data-file]")) {
    row.classList.toggle("playing", row.dataset.file === now.fileID);
  }
}
