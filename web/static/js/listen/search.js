// Search: artists, tracks and other listeners, as you type.
import { h, fill } from "../dom.js";
import { get } from "../api.js";
import * as player from "./player.js";
import { libraryData, canBuy } from "./library-data.js";
import { trackRow, personCard, shelf, buyButton, avatar, personName, followButton, highlight } from "./parts.js";
import { icon } from "../icons.js";

export async function page(parts, me, params) {
  const lib = await libraryData(me);
  const results = h("div", { class: "results" });
  const input = h("input", { type: "search", class: "search-input", placeholder: "Artists, tracks or people", "aria-label": "Search",
    value: params.get("q") || "", maxlength: 100, autocomplete: "off" });
  let timer, latest = 0;
  const run = async () => {
    const q = input.value.trim();
    history.replaceState(null, "", q ? `#/search?q=${encodeURIComponent(q)}` : "#/search");
    if (!q) { fill(results, h("p", { class: "muted" }, "Find artists to follow, music to buy and play, and other listeners.")); return; }
    const mine = ++latest;
    try {
      const r = await get(`/search?q=${encodeURIComponent(q)}`);
      if (mine === latest) show(results, r, lib, me);
    } catch (e) {
      if (mine === latest) fill(results, h("p", { class: "error" }, e.message));
    }
  };
  input.addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(run, 250); });
  await run();
  setTimeout(() => input.focus(), 0);
  return [
    h("h1", { class: "visually-hidden" }, "Search"),
    h("label", { class: "search-box" }, icon("search", 20), input),
    results,
  ];
}

function personRow(p) {
  return h("li", { class: "person-row" },
    h("a", { href: `#/people/${p.id}`, class: "row" }, avatar(p, "small"),
      h("span", {}, h("strong", {}, personName(p)), h("span", { class: "sub" }, ` ${p.followers} follower${p.followers === 1 ? "" : "s"}`))),
    followButton(p));
}

function show(el, r, lib, me) {
  const tracks = h("ol", { class: "track-list" }, r.tracks.map((l, n) => trackRow(n + 1, l, {
    play: lib.playFile(l.file_id),
    action: l.owned ? h("span", { class: "badge ok" }, "In your library") : canBuy(me) && buyButton(l),
  })));
  player.watch(tracks, (now) => highlight(tracks, now));
  const none = !r.artists.length && !r.tracks.length && !r.people.length;
  fill(el,
    none && h("p", { class: "muted" }, "Nothing found. Try part of a name or title."),
    shelf("Artists", r.artists.map(personCard)),
    r.tracks.length > 0 && h("section", { class: "stack" }, h("h2", {}, "Tracks"), tracks),
    r.people.length > 0 && h("section", { class: "stack" }, h("h2", {}, "People"), h("ul", { class: "plain people" }, r.people.map(personRow))));
}
