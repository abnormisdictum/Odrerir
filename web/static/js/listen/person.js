// A person's page: an artist page with their music when they sell any,
// and who they follow and who follows them.
import { h } from "../dom.js";
import { get } from "../api.js";
import { fmt } from "../money.js";
import * as player from "./player.js";
import { libraryData, canBuy } from "./library-data.js";
import { trackRow, personCard, shelf, buyButton, avatar, personName, followButton, highlight } from "./parts.js";

const plural = (n, one) => `${n} ${one}${n === 1 ? "" : "s"}`;

export async function page(parts, me) {
  const [r, lib] = await Promise.all([get(`/people/${parts[1]}`), libraryData(me)]);
  const p = r.person;
  const stats = h("p", { class: "muted" });
  const showStats = () => { stats.textContent = `${plural(p.followers, "follower")} · ${p.following} following`; };
  showStats();
  const owned = r.tracks.filter((l) => lib.playFile(l.file_id));
  const list = h("ol", { class: "track-list" }, r.tracks.map((l, n) => trackRow(n + 1, l, {
    play: lib.playFile(l.file_id),
    action: l.owned ? h("span", { class: "badge ok" }, "In your library")
      : canBuy(me) ? buyButton(l) : h("span", { class: "small muted" }, fmt(l.total, l.currency)),
  })));
  player.watch(list, (now) => highlight(list, now));
  return [
    h("header", { class: "profile-head" },
      avatar(p, "xl"),
      h("div", { class: "stack-sm" },
        h("p", { class: "label" }, p.is_artist ? "Artist" : "Profile"),
        h("h1", {}, personName(p)),
        stats,
        h("div", { class: "row" },
          owned.length > 0 && h("button", { class: "btn", type: "button", onclick: () => {
            const queue = lib.queue.filter((i) => owned.some((l) => l.file_id === i.file_id));
            player.play(queue, 0);
          } }, "Play"),
          followButton(p, (on) => { p.followers += on ? 1 : -1; showStats(); }),
          p.is_me && h("a", { class: "btn secondary small", href: "#/account" }, "Edit your name")))),
    p.is_artist && h("section", { class: "stack" }, h("h2", {}, "Tracks"),
      r.tracks.length ? list : h("p", { class: "muted" }, "Nothing on sale right now.")),
    shelf("Following", r.following.map(personCard)),
    shelf("Followers", r.followers.map(personCard)),
    !p.is_artist && !r.following.length && !r.followers.length && h("p", { class: "muted" }, `${personName(p)} isn't following anyone yet.`),
  ];
}
