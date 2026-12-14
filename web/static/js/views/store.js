// The store, for listeners: tracks on sale, buying them through the
// artist's payment provider, and what they have bought. Card details are
// only ever typed on the provider's own page.
import { h, toast, date } from "../dom.js";
import { get, post } from "../api.js";
import { fmt, ORDER_STATUS } from "../money.js";

export const orderBadge = (s) => h("span", { class: `badge ${ORDER_STATUS[s]?.[1] || ""}` }, ORDER_STATUS[s]?.[0] || s);
const testBadge = (test) => test && h("span", { class: "badge", title: "No real money moves." }, "Test");

// priceLine shows what the listener pays and how it splits.
export function priceLine(price, fee, total, cur) {
  return fee
    ? h("p", { class: "small muted" }, `${fmt(price, cur)} to the artist + ${fmt(fee, cur)} platform fee`)
    : h("p", { class: "small muted" }, "All of it goes to the artist.");
}

export async function page() {
  const res = await get("/store");
  if (!res.open) {
    return [h("h1", {}, "Store"), h("section", { class: "card" }, h("p", { class: "muted" }, "The store is not open yet. An administrator has to choose its currency first."))];
  }
  const buy = (l) => async (e) => {
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      const out = await post("/me/orders", { file_id: l.file_id });
      location.assign(out.redirect_url); // the provider's own checkout page
    } catch (x) { toast(x.message); btn.disabled = false; }
  };
  return [
    h("h1", {}, "Store"),
    h("p", { class: "muted" }, "You pay on the artist's payment provider's own page. Odrerir never sees your card or bank details."),
    res.listings.length
      ? h("div", { class: "stack" }, res.listings.map((l) => h("section", { class: "card row between", "data-file": l.file_id },
        h("div", {}, h("h2", {}, l.title), h("p", {}, `by ${l.artist_name}`), priceLine(l.price, l.fee, l.total, l.currency)),
        h("div", { class: "stack-sm buy-col" },
          h("strong", { class: "price" }, fmt(l.total, l.currency)), testBadge(l.test),
          l.owned ? h("span", { class: "badge ok" }, "In your library")
            : h("button", { class: "btn", type: "button", onclick: buy(l) }, "Buy")))))
      : h("section", { class: "card" }, h("p", { class: "muted" }, "Nothing is on sale yet.")),
  ];
}

// purchases is the listener's library and orders; with an order id it
// is where the payment provider sends them back, and checks the payment.
export async function purchases(parts) {
  const id = parts[1];
  const top = id ? await orderCard(id) : null;
  const [lib, orders] = await Promise.all([get("/me/library"), get("/me/orders")]);
  return [
    h("h1", {}, "My purchases"),
    top,
    h("section", { class: "card stack" },
      h("h2", {}, "Library"),
      lib.length ? h("ul", { class: "plain stack-sm" }, lib.map((it) => h("li", { class: "row between" },
        h("span", {}, h("strong", {}, it.title), ` by ${it.artist_name} `, testBadge(!it.live)),
        h("span", { class: "small muted" }, it.key_state === "ready" ? h("a", { href: "#/library" }, "Play in your library")
          : it.waiting_for === "your_key" ? "Set up your encryption key in your library to unlock it" : "Waiting for the artist to unlock it")))) :
        h("p", { class: "muted" }, "Tracks you buy appear here.")),
    h("section", { class: "card stack" },
      h("h2", {}, "Orders"),
      orders.length ? h("div", { class: "table-scroll" }, h("table", {},
        h("thead", {}, h("tr", {}, h("th", {}, "Date"), h("th", {}, "Track"), h("th", {}, "Paid"), h("th", {}, "Status"))),
        h("tbody", {}, orders.map((o) => h("tr", {},
          h("td", {}, date(o.created_at)), h("td", {}, o.title, " ", testBadge(!o.live)),
          h("td", {}, fmt(o.total, o.currency)), h("td", {}, orderBadge(o.status))))))) :
        h("p", { class: "muted" }, "No orders yet.")),
  ];
}

// orderCard asks the server to check an order with the provider, a few
// times while the provider is still working on it.
async function orderCard(id) {
  const card = h("section", { class: "card stack", role: "status" });
  const show = (o) => {
    const msg = {
      paid: "Thank you! The payment went through and the track is in your library.",
      pending: "Waiting for the payment provider to confirm the payment. This page checks again by itself.",
      failed: "The payment was not completed, so nothing was charged. You can try again from the store.",
      attention: "The payment provider reported something unexpected. An administrator will look at it.",
      refunded: "This purchase was refunded.",
    }[o.status] || "";
    card.replaceChildren(h("div", { class: "row between" }, h("h2", {}, o.title), orderBadge(o.status)),
      h("p", {}, msg), h("p", { class: "small muted" }, fmt(o.total, o.currency)));
  };
  let o;
  try { o = await post(`/me/orders/${id}/check`); } catch (x) { return h("section", { class: "card" }, h("p", { class: "error" }, x.message)); }
  show(o);
  let tries = 0;
  const again = async () => {
    if (o.status !== "pending" || tries++ > 10 || !card.isConnected) return;
    try { o = await post(`/me/orders/${id}/check`); show(o); } catch { /* try later */ }
    setTimeout(again, 3000);
  };
  setTimeout(again, 3000);
  return card;
}

// testCheckout is the test provider's checkout page: no money moves.
export async function testCheckout(parts) {
  const o = await get(`/me/orders/${parts[1]}`);
  const answer = (pay) => async (e) => {
    e.currentTarget.disabled = true;
    try { await post(`/me/orders/${o.id}/test-checkout`, { pay }); } catch (x) { toast(x.message); }
    location.hash = `#/purchases/${o.id}`;
  };
  return [
    h("p", { class: "label" }, "Test payment"),
    h("h1", {}, "Test checkout"),
    h("section", { class: "card stack" },
      h("p", {}, "This is the test payment provider. No real money moves, and the purchase is kept in the test books."),
      h("h2", {}, o.title), h("p", { class: "price" }, fmt(o.total, o.currency)),
      o.status === "pending"
        ? h("div", { class: "row" },
          h("button", { class: "btn", type: "button", onclick: answer(true) }, "Pay (test)"),
          h("button", { class: "btn secondary", type: "button", onclick: answer(false) }, "Decline"))
        : h("p", {}, orderBadge(o.status))),
  ];
}
