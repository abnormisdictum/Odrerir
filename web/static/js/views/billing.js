// The organization's store and books: currency, platform fee and payment
// providers (admins); every sale with refunds, and the double-entry books
// (admins and the "Sales and books" permission).
import { h, fill, form, field, toast, date } from "../dom.js";
import { get, post, put } from "../api.js";
import { fmt, decimal, parseDecimal, feeText, ORDER_STATUS } from "../money.js";
import { orderBadge } from "./store.js";

// settings is the store settings page (admins).
export async function settings(base) {
  const res = await get(base + "/billing");
  const s = res.settings;
  const allProviders = res.providers.map((p) => p.id);
  const chosen = new Set(s.providers.length ? s.providers : allProviders);
  const mode = h("select", { name: "mode", onchange: () => showFee() },
    [["none", "No fee"], ["percent", "A percentage of the price"], ["flat", "A flat amount per purchase"]].map(([v, l]) =>
      h("option", { value: v, selected: s.fee.mode === v }, l)));
  const currency = h("select", { name: "currency", required: true },
    h("option", { value: "" }, "Choose a currency"),
    res.currencies.map((c) => h("option", { value: c, selected: s.currency === c }, c)));
  const feeBox = h("div", {});
  const showFee = () => fill(feeBox,
    mode.value === "percent" && field("Percentage (for example 2.5)", { name: "percent", required: true, inputmode: "decimal",
      value: s.fee.mode === "percent" ? String(s.fee.basis_points / 100) : "" }),
    mode.value === "flat" && field("Amount per purchase, in the store currency", { name: "flat", required: true, inputmode: "decimal",
      value: s.fee.mode === "flat" ? decimal(s.fee.flat, s.currency) : "" }));
  showFee();
  return [
    h("h1", {}, "Store settings"),
    h("p", { class: "muted" }, "Artists set their own prices and connect their own payment provider accounts. The platform fee is added on top of the artist's price, and each sale keeps the fee rule it was made under."),
    h("section", { class: "card" }, form([
      h("label", { class: "field" }, h("span", {}, "Store currency (ISO 4217)"), currency,
        h("span", { class: "small muted" }, "Every price is in this currency. Changing it later takes tracks off sale until their artists set new prices.")),
      h("label", { class: "field" }, h("span", {}, "Platform fee"), mode), feeBox,
      h("fieldset", { class: "stack-sm" }, h("legend", {}, "Payment providers artists may use"),
        res.providers.map((p) => h("label", { class: "check" },
          h("input", { type: "checkbox", name: "p." + p.id, checked: chosen.has(p.id) }), " ", p.name))),
      h("label", { class: "check" }, h("input", { type: "checkbox", name: "test_payments", checked: s.test_payments }),
        " Allow test payments (providers' test modes, where no real money moves). Test sales are kept in separate test books, but still add the track to the listener's library."),
    ], "Save", async (v) => {
      const fee = { mode: v.mode };
      if (v.mode === "percent") {
        const bp = parseDecimal(v.percent, "EUR"); // two decimals: hundredths of a percent
        if (!bp) throw new Error("Enter a percentage such as 2.5.");
        fee.basis_points = bp;
      }
      if (v.mode === "flat") {
        const n = parseDecimal(v.flat, v.currency);
        if (!n) throw new Error("Enter the flat fee, such as 0.30.");
        fee.flat = n;
      }
      const providers = allProviders.filter((id) => v["p." + id] === "on");
      if (!providers.length) throw new Error("Allow at least one payment provider.");
      await put(base + "/billing", { currency: v.currency, fee, providers: providers.length === allProviders.length ? [] : providers,
        test_payments: v.test_payments === "on" });
      toast("Store settings saved.");
    })),
  ];
}

// sales lists every sale of the organization, with refunds.
export async function sales(orgID) {
  const body = h("div", { class: "stack" });
  let status = "";
  const render = async () => {
    const list = await get(`/orgs/${orgID}/orders${status ? "?status=" + status : ""}`);
    const chip = (id, label) => h("button", { type: "button", class: "chip", "aria-pressed": String(status === id),
      onclick: () => { status = id; render(); } }, label);
    fill(body,
      h("div", { class: "chips", role: "group", "aria-label": "Show" }, chip("", "All"), Object.entries(ORDER_STATUS).map(([id, [l]]) => chip(id, l))),
      list.length ? h("section", { class: "card table-scroll" }, h("table", {},
        h("thead", {}, h("tr", {}, ["Date", "Track", "Artist", "Buyer", "Paid", "Artist's share", "Platform fee", "Provider", "Status", ""].map((t) => h("th", {}, t)))),
        h("tbody", {}, list.map((o) => h("tr", {},
          h("td", {}, date(o.created_at)), h("td", {}, o.title), h("td", {}, o.artist_name), h("td", {}, o.listener_name),
          h("td", {}, fmt(o.total, o.currency)), h("td", {}, fmt(o.price, o.currency)), h("td", {}, fmt(o.fee, o.currency)),
          h("td", {}, o.provider === "test" ? "Test provider" : o.provider, " ", !o.live && h("span", { class: "badge" }, "Test")),
          h("td", {}, orderBadge(o.status), o.problem && h("div", { class: "small muted" }, o.problem)),
          h("td", {}, (o.status === "paid" || o.status === "attention") && h("button", { class: "btn secondary small", type: "button", onclick: async (e) => {
            const btn = e.currentTarget;
            if (!confirm(`Refund ${fmt(o.total, o.currency)} to ${o.listener_name} through the artist's payment account? It is reversed in the books.`)) return;
            btn.disabled = true;
            try { await post(`/orgs/${orgID}/orders/${o.id}/refund`); toast("Refunded."); render(); } catch (x) { toast(x.message); btn.disabled = false; }
          } }, "Refund"))))))) :
        h("section", { class: "card" }, h("p", { class: "muted" }, "No sales here.")));
  };
  await render();
  return [h("h1", {}, "Sales"), body];
}

const KIND = { sale: "Sale", collected: "Kept by artist", fee_payment: "Fee payment", reversal: "Reversal" };

// books shows the double-entry books: totals, fees due, trial balance and
// journal, with checks and a CSV export.
export async function books(orgID) {
  const base = `/orgs/${orgID}/books`;
  const body = h("div", { class: "stack" });
  let test = false;
  const q = () => (test ? "?test=1" : "");
  const render = async () => {
    const res = await get(base + q());
    const names = Object.fromEntries(res.chart.map((a) => [a.code, a.name]));
    const chip = (v, label) => h("button", { type: "button", class: "chip", "aria-pressed": String(test === v), onclick: () => { test = v; render(); } }, label);
    fill(body,
      h("div", { class: "row between" },
        h("div", { class: "chips", role: "group", "aria-label": "Books" }, chip(false, "Live books"), chip(true, "Test books")),
        h("div", { class: "row" },
          h("button", { class: "btn secondary small", type: "button", onclick: verify }, "Check the books"),
          h("button", { class: "btn secondary small", type: "button", onclick: download }, "Download journal (CSV)"))),
      res.totals.length ? h("div", { class: "row totals" }, res.totals.map((t) => h("section", { class: "card stack-sm" },
        h("p", { class: "label" }, t.currency),
        h("p", {}, "Sales (what listeners paid): ", h("strong", {}, fmt(t.sales, t.currency))),
        h("p", {}, "Platform fee income: ", h("strong", {}, fmt(t.income, t.currency))),
        h("p", { class: "small" }, t.debit === t.credit ? h("span", { class: "badge ok" }, "Debits equal credits") : h("span", { class: "badge off" }, "Out of balance"))))) :
        h("section", { class: "card" }, h("p", { class: "muted" }, "Nothing has been booked yet.")),
      feesDue(base, res.fees_due, test, render),
      trialBalance(res, names),
      await journal(base, q, names, render));
  };
  const verify = async () => {
    try {
      const r = await post(base + "/verify");
      toast(r.ok ? `All ${r.entries} entries are intact and in order.` : `Problem at entry ${r.bad_seq}: ${r.problem}`);
    } catch (x) { toast(x.message); }
  };
  const download = async () => {
    try {
      const r = await get(base + "/export" + q());
      const a = h("a", { href: URL.createObjectURL(new Blob([r.csv], { type: "text/csv" })), download: r.name });
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    } catch (x) { toast(x.message); }
  };
  await render();
  return [h("h1", {}, "Books"),
    h("p", { class: "muted" }, "Double-entry books in each currency's smallest unit. Entries are never changed or deleted: refunds and corrections are new entries that reverse old ones, and each entry is chained to the one before, so any change would show. The organization acts as an agent for its artists (IFRS 15), so only platform fees are its income."),
    body];
}

function feesDue(base, due, test, render) {
  return h("section", { class: "card stack" },
    h("h2", {}, "Platform fees due from artists"),
    h("p", { class: "small muted" }, "Artists collect the whole payment in their own accounts, so they owe the platform fee. Record what each artist pays over."),
    due.length ? h("ul", { class: "plain stack" }, due.map((d) => h("li", { class: "stack-sm" },
      h("div", { class: "row between" }, h("strong", {}, d.artist_name),
        h("span", {}, d.amount > 0 ? `owes ${fmt(d.amount, d.currency)}` : `is owed ${fmt(-d.amount, d.currency)} back (refunds after payment)`)),
      d.amount > 0 && h("details", {}, h("summary", {}, "Record a payment"),
        form([field(`Amount received (${d.currency})`, { name: "amount", required: true, inputmode: "decimal", value: decimal(d.amount, d.currency) }),
          field("Note, such as a bank reference (optional)", { name: "memo", maxlength: 300 })], "Record", async (v) => {
          await post(base + "/fee-payments", { artist_id: d.artist_id, currency: d.currency, amount: v.amount, memo: v.memo || "", test });
          toast("Payment recorded.");
          render();
        }))))) : h("p", { class: "muted" }, "No artist owes anything."));
}

function trialBalance(res, names) {
  if (!res.balances.length) return null;
  const rows = res.balances.filter((b) => b.debit || b.credit);
  return h("details", { class: "card" },
    h("summary", {}, h("strong", {}, "Trial balance")),
    h("div", { class: "table-scroll" }, h("table", {},
      h("thead", {}, h("tr", {}, ["Account", "", "Artist", "Debits", "Credits", "Balance"].map((t) => h("th", {}, t)))),
      h("tbody", {}, rows.map((b) => h("tr", {},
        h("td", {}, b.code), h("td", {}, names[b.code]), h("td", {}, b.party_name),
        h("td", {}, fmt(b.debit, b.currency)), h("td", {}, fmt(b.credit, b.currency)),
        h("td", {}, b.debit >= b.credit ? `${fmt(b.debit - b.credit, b.currency)} Dr` : `${fmt(b.credit - b.debit, b.currency)} Cr`)))))));
}

async function journal(base, q, names, render) {
  const list = h("div", { class: "stack" });
  const more = h("button", { class: "btn secondary small", type: "button" }, "Older entries");
  const load = async (before) => {
    const sep = q() ? "&" : "?";
    const page = await get(base + "/journal" + q() + (before ? `${sep}before=${before}` : ""));
    list.append(...page.map((e) => entryCard(base, e, names, render)));
    if (page.length < 100) more.remove();
    else more.onclick = () => load(page[page.length - 1].seq);
  };
  const card = h("section", { class: "card stack" }, h("h2", {}, "Journal"), list, more);
  await load(0);
  return card;
}

function entryCard(base, e, names, render) {
  return h("details", { class: "entry" },
    h("summary", {}, h("strong", {}, `#${e.seq} `), KIND[e.kind] || e.kind, " · ", e.memo, " ",
      h("span", { class: "small muted" }, date(e.posted_at)), e.reversed_by && h("span", { class: "badge" }, "Reversed")),
    h("table", {}, h("tbody", {}, e.lines.map((l) => h("tr", {},
      h("td", {}, l.code), h("td", {}, names[l.code], l.party_name && ` · ${l.party_name}`),
      h("td", {}, l.debit ? fmt(l.debit, e.currency) : ""), h("td", {}, l.credit ? fmt(l.credit, e.currency) : ""))))),
    e.kind === "fee_payment" && !e.reversed_by && h("button", { class: "btn danger small", type: "button", onclick: async () => {
      const memo = prompt("Why is this payment being reversed? (optional)", "");
      if (memo === null) return;
      try { await post(`${base}/entries/${e.id}/reverse`, { memo }); toast("Reversed."); render(); } catch (x) { toast(x.message); }
    } }, "Reverse this payment"));
}
