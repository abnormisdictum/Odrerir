// Home: what to play next, new music from artists you follow and in the
// store, and the people you follow.
import { h } from "../dom.js";
import { get } from "../api.js";
import { libraryData, canBuy } from "./library-data.js";
import { trackCard, personCard, shelf, buyButton } from "./parts.js";

function greeting(me) {
  const hr = new Date().getHours();
  const part = hr < 5 ? "Good evening" : hr < 12 ? "Good morning" : hr < 18 ? "Good afternoon" : "Good evening";
  return me.user.name ? `${part}, ${me.user.name.split(/\s+/)[0]}` : part;
}

export async function page(parts, me) {
  const [lib, following, shop] = await Promise.all([
    libraryData(me), get("/me/following"), canBuy(me) ? get("/store").catch(() => null) : null]);
  const listings = shop?.open ? shop.listings : [];
  const card = (l) => trackCard(l, { play: lib.playFile(l.file_id), action: !l.owned && buyButton(l) });
  const followed = new Set(following.map((p) => p.id));
  const fromFollowed = listings.filter((l) => followed.has(l.artist_id));
  const recent = lib.items.slice(0, 8).map((it) => trackCard(it, { play: lib.playFile(it.file_id) }));
  const empty = !recent.length && !listings.length && !following.length;
  return [
    h("p", { class: "label" }, "By the people, for the listeners, of the artists."),
    h("h1", {}, greeting(me)),
    !me.user.mfa && h("div", { class: "card row between notice" },
      h("span", {}, "Two-factor authentication is off. Turning it on protects your account if your password leaks."),
      h("a", { class: "btn secondary small", href: "#/account" }, "Turn it on")),
    shelf("Jump back in", recent, h("a", { class: "small", href: "#/library" }, "Your library")),
    shelf("New from artists you follow", fromFollowed.slice(0, 12).map(card)),
    shelf("New in the store", listings.slice(0, 12).map(card), canBuy(me) && h("a", { class: "small", href: "#/store" }, "Show all")),
    shelf("Artists and people you follow", following.slice(0, 12).map(personCard)),
    empty && h("section", { class: "card stack" },
      h("h2", {}, "Find something to listen to"),
      h("p", { class: "muted" }, "Search for artists, tracks and other listeners in your organization, and follow them to see their new music here."),
      h("a", { class: "btn", href: "#/search" }, "Search")),
  ];
}
