// Selling, for artists: their own payment provider accounts, prices for
// their published tracks, and their sales. Money goes straight to the
// artist's own account; the organization's platform fee is added on top.
import { h, fill, form, field, toast, date, copyBox } from "../dom.js";
import { get, post, put, del } from "../api.js";
import { fmt, decimal, feeOn, feeText, parseDecimal } from "../money.js";
import { orderBadge } from "./store.js";
import * as keys from "../crypto/keys.js";
import { shareWithService, servicePublicKey } from "../crypto/tracks.js";
import { askUnlock } from "../listen/unlock.js";

// shareKeys lets buyers play the given tracks: each track's key is wrapped
// in this browser to the organization's key service. It needs the
// artist's unlocked key; false if they did not unlock it.
async function shareKeys(fileIDs) {
  if (!fileIDs.length) return true;
  if (!keys.isUnlocked() && !(await askUnlock())) return false;
  const [{ files }, svc] = await Promise.all([get("/me/files"), servicePublicKey()]);
  for (const id of fileIDs) {
    const f = files.find((x) => x.id === id);
    if (f) await shareWithService(f, svc);
  }
  return true;
}

export async function page() {
  const body = h("div", { class: "stack" });
  const render = async () => {
    const [prov, accounts, tracks, sales] = await Promise.all([
      get("/payment-providers"), get("/me/payment-accounts"), get("/me/tracks"), get("/me/sales")]);
    fill(body, accountsCard(prov, accounts, render), tracksCard(tracks, accounts, prov, render), salesCard(sales, render));
  };
  await render();
  return [h("h1", {}, "Selling"),
    h("p", { class: "muted" }, "Connect your own payment provider account, then put your published tracks on sale. Listeners pay on the provider's page, straight into your account."),
    body];
}

function accountsCard(prov, accounts, render) {
  const active = accounts.filter((a) => !a.disabled);
  const settings = h("div", { class: "stack" });
  const pick = h("select", { name: "provider", required: true, onchange: () => showFields() },
    h("option", { value: "" }, "Choose a provider"),
    prov.providers.map((p) => h("option", { value: p.id }, p.name + (prov.currency && !p.currencies.includes(prov.currency) ? ` (does not take ${prov.currency})` : ""))));
  const showFields = () => {
    const p = prov.providers.find((x) => x.id === pick.value);
    fill(settings, p && p.fields.map((f) => f.choice
      ? h("label", { class: "field" }, h("span", {}, f.label),
        h("select", { name: "s." + f.id, required: true }, f.choice.map((c) => h("option", { value: c }, c))),
        h("span", { class: "small muted" }, f.help))
      : h("div", {}, field(f.label, { name: "s." + f.id, type: f.secret ? "password" : "text", required: true, maxlength: 512, autocomplete: "off" }),
        h("p", { class: "small muted" }, f.help))));
  };
  return h("section", { class: "card stack" },
    h("h2", {}, "Payment accounts"),
    active.length ? h("ul", { class: "plain stack" }, active.map((a) => h("li", { class: "stack-sm" },
      h("div", { class: "row between" },
        h("span", {}, h("strong", {}, a.label), a.label !== a.provider_name && ` · ${a.provider_name}`, " ", h("span", { class: `badge ${a.live ? "ok" : ""}` }, a.live ? "Live" : "Test")),
        h("button", { class: "btn danger small", type: "button", onclick: async () => {
          if (!confirm(`Stop using ${a.label}? Tracks sold through it go off sale. Past sales can still be refunded.`)) return;
          try { await del(`/me/payment-accounts/${a.id}`); toast("Account removed."); render(); } catch (x) { toast(x.message); }
        } }, "Remove")),
      a.provider !== "test" && h("div", { class: "small" },
        h("p", { class: "muted" }, "Optional: add this address as a webhook in your provider's dashboard, so payments are confirmed at once even if the listener closes the page. Odrerir also checks every few minutes."),
        copyBox(a.notify_url))))) :
      h("p", { class: "muted" }, "No account yet."),
    h("details", {},
      h("summary", {}, "Connect an account"),
      form([pick, settings, field("Name for this account (optional)", { name: "label", maxlength: 80 })], "Connect", async (v) => {
        const s = {};
        for (const [k, val] of Object.entries(v)) if (k.startsWith("s.")) s[k.slice(2)] = val;
        await post("/me/payment-accounts", { provider: v.provider, label: v.label || "", settings: s });
        toast("Account connected. Its keys are sealed and never shown again.");
        render();
      })),
    !prov.test_payments && h("p", { class: "small muted" }, "This organization only takes real payments, so test keys are refused."));
}

function tracksCard(res, accounts, prov, render) {
  const cur = res.currency;
  const usable = accounts.filter((a) => !a.disabled);
  if (!cur) return h("section", { class: "card" }, h("h2", {}, "Your tracks"), h("p", { class: "muted" }, "The store is not open yet: an administrator has to choose its currency."));
  const locked = res.tracks.filter((t) => t.listing && !t.listing.key_shared).map((t) => t.file_id);
  return h("section", { class: "card stack" },
    h("h2", {}, "Your tracks"),
    h("p", { class: "small muted" }, `Prices are in ${cur}. Listeners pay your price plus the organization's ${feeText(res.fee, cur)}.`),
    locked.length > 0 && h("div", { class: "notice row between" },
      h("span", {}, `Buyers can't play ${locked.length === 1 ? "one of your tracks" : `${locked.length} of your tracks`} yet. Unlock them with your encryption key; it stays on this device.`),
      h("button", { class: "btn small", type: "button", onclick: async (e) => {
        e.currentTarget.disabled = true;
        try { if (await shareKeys(locked)) toast("Buyers can now play your tracks."); render(); } catch (x) { toast(x.message); render(); }
      } }, "Unlock for buyers")),
    res.tracks.length ? res.tracks.map((t) => trackForm(t, usable, cur, res.fee, render)) :
      h("p", { class: "muted" }, "Tracks appear here once they are published by the upload workflow."));
}

function trackForm(t, accounts, cur, fee, render) {
  const l = t.listing;
  const preview = h("p", { class: "small muted" });
  const update = (text) => {
    const n = parseDecimal(text, cur);
    preview.textContent = n ? `Listeners pay ${fmt(n + feeOn(fee, n), cur)}; you get ${fmt(n, cur)}.` : "";
  };
  const price = field(`Price (${cur})`, { name: "price", required: true, inputmode: "decimal", value: l && l.currency === cur ? decimal(l.price, cur) : "",
    oninput: (e) => update(e.target.value) });
  update(l && l.currency === cur ? decimal(l.price, cur) : "");
  return h("details", { class: "card-inner", open: !l },
    h("summary", {}, h("strong", {}, l?.title || `Track ${t.file_id.slice(0, 8)}`), " ",
      l?.on_sale ? h("span", { class: "badge ok" }, `On sale · ${fmt(l.price, l.currency)}`) : h("span", { class: "badge" }, "Not on sale"),
      l && !l.key_shared && [" ", h("span", { class: "badge off" }, "Locked for buyers")],
      h("span", { class: "small muted" }, ` published ${date(t.published_at)}`)),
    accounts.length ? form([
      field("Title shown in the store", { name: "title", required: true, maxlength: 200, value: l?.title || "" }),
      price, preview,
      h("label", { class: "field" }, h("span", {}, "Paid into"),
        h("select", { name: "account_id", required: true }, accounts.map((a) => h("option", { value: a.id, selected: l?.account_id === a.id }, a.label === a.provider_name ? a.label : `${a.label} (${a.provider_name})`)))),
      h("label", { class: "check" }, h("input", { type: "checkbox", name: "on_sale", checked: l ? l.on_sale : true }), " On sale"),
    ], "Save", async (v) => {
      await put(`/me/tracks/${t.file_id}`, { title: v.title, price: v.price, account_id: v.account_id, on_sale: v.on_sale === "on" });
      const shared = l?.key_shared || (await shareKeys([t.file_id]));
      toast(shared ? "Saved." : "Saved. Buyers can play it once you unlock it for them.");
      render();
    }) : h("p", { class: "muted" }, "Connect a payment account first."));
}

function salesCard(sales, render) {
  return h("section", { class: "card stack" },
    h("h2", {}, "Sales"),
    sales.length ? h("div", { class: "table-scroll" }, h("table", {},
      h("thead", {}, h("tr", {}, h("th", {}, "Date"), h("th", {}, "Track"), h("th", {}, "Buyer"), h("th", {}, "Paid"),
        h("th", {}, "Yours"), h("th", {}, "Platform fee"), h("th", {}, "Status"), h("th", {}))),
      h("tbody", {}, sales.map((o) => h("tr", {},
        h("td", {}, date(o.created_at)), h("td", {}, o.title, o.live ? "" : " (test)"), h("td", {}, o.listener_name),
        h("td", {}, fmt(o.total, o.currency)), h("td", {}, fmt(o.price, o.currency)), h("td", {}, fmt(o.fee, o.currency)),
        h("td", {}, orderBadge(o.status), o.problem && h("div", { class: "small muted" }, o.problem)),
        h("td", {}, (o.status === "paid" || o.status === "attention") && h("button", { class: "btn secondary small", type: "button", onclick: async (e) => {
          const btn = e.currentTarget;
          if (!confirm(`Refund ${fmt(o.total, o.currency)} to ${o.listener_name}? The track leaves their library.`)) return;
          btn.disabled = true;
          try { await post(`/me/sales/${o.id}/refund`); toast("Refunded."); render(); } catch (x) { toast(x.message); btn.disabled = false; }
        } }, "Refund"))))))) :
      h("p", { class: "muted" }, "No sales yet."),
    h("p", { class: "small muted" }, "You collect the platform fee with each sale and pay it over to the organization; it records what it receives."));
}
