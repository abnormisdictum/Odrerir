// Your library: the tracks you bought, ready to play, and who you follow.
import { h, fill } from "../dom.js";
import { get } from "../api.js";
import * as keys from "../crypto/keys.js";
import { keyCard } from "../views/files.js";
import * as player from "./player.js";
import { libraryData } from "./library-data.js";
import { trackRow, personCard, shelf, highlight } from "./parts.js";

// waitingNote says why a bought track cannot play yet.
function waitingNote(it, listen) {
  if (it.key_state === "ready") return listen ? null : h("span", { class: "small muted" }, "Listening is not allowed for you here");
  return h("span", { class: "badge", title: it.waiting_for === "your_key"
    ? "Set up your encryption key above; the track unlocks within a minute."
    : "The artist has to open their Selling page once to unlock it for buyers." },
  it.waiting_for === "your_key" ? "Waiting for your key" : "Waiting for the artist");
}

export async function page(parts, me) {
  const body = h("div", { class: "page-sections" });
  const render = async () => {
    const [lib, following, saved] = await Promise.all([libraryData(me), get("/me/following"), keys.remote()]);
    const list = h("ol", { class: "track-list" }, lib.items.map((it, n) =>
      trackRow(n + 1, it, { play: lib.playFile(it.file_id), action: waitingNote(it, lib.listen) })));
    player.watch(list, (now) => highlight(list, now));
    fill(body,
      !saved && lib.items.length > 0 && h("div", { class: "stack" },
        h("p", {}, "Your tracks are encrypted for you alone. Set up your encryption key to unlock them."),
        keyCard(render)),
      h("section", { class: "stack" },
        h("div", { class: "row between" }, h("h2", {}, "Tracks"),
          lib.queue.length > 0 && h("button", { class: "btn", type: "button", onclick: () => player.play(lib.queue, 0) }, "Play all")),
        lib.items.length ? list : h("div", { class: "card" },
          h("p", { class: "muted" }, "Tracks you buy appear here."),
          (me.features || []).includes("buy") && h("a", { class: "btn secondary", href: "#/search" }, "Find music"))),
      shelf("Following", following.map(personCard)));
  };
  await render();
  return [h("p", { class: "label" }, "Your library"), h("h1", {}, "Your music"), body];
}
