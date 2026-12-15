// Router and page shell. Routes live in the URL fragment (#/...), so
// tokens in links (#/setup/...) never reach the server or its logs.
import { h, mount } from "./dom.js";
import { get, post } from "./api.js";
import { apply } from "./theme.js";
import * as authViews from "./views/auth.js";
import * as account from "./views/account.js";
import * as org from "./views/org.js";
import * as system from "./views/system.js";
import * as firstrun from "./views/firstrun.js";
import * as files from "./views/files.js";
import * as reviews from "./views/reviews.js";
import * as runs from "./views/runs.js";
import * as shop from "./views/store.js";
import * as selling from "./views/selling.js";
import * as billing from "./views/billing.js";
import * as listenHome from "./listen/home.js";
import * as search from "./listen/search.js";
import * as library from "./listen/library.js";
import * as person from "./listen/person.js";
import * as player from "./listen/player.js";
import * as keys from "./crypto/keys.js";
import { icon } from "./icons.js";

export const state = { me: null };

// loadMe fetches the signed-in user, or null.
export async function loadMe() {
  try {
    state.me = await get("/me");
    apply(state.me.user.theme, state.me.user.accent);
  } catch {
    state.me = null;
  }
  return state.me;
}

// Pages that work without being signed in.
const publicRoutes = {
  login: authViews.login,
  setup: authViews.setup,
  bootstrap: authViews.bootstrap,
  join: authViews.join,
};

// Pages for signed-in users: [render, who may see it].
const routes = {
  "": [(parts, me) => (me.user.org_id ? listenHome.page(parts, me) : home(parts, me)), () => true],
  search: [search.page, (me) => Boolean(me.user.org_id)],
  library: [library.page, (me) => Boolean(me.user.org_id)],
  people: [person.page, (me, parts) => Boolean(me.user.org_id) && /^[0-9a-f-]{36}$/.test(parts[1] || "")],
  account: [account.page, () => true],
  files: [files.page, (me) => Boolean(me.user.org_id)],
  reviews: [reviews.page, isReviewer],
  runs: [(parts, me) => runs.page(me.user.org_id), (me) => (me.features || []).includes("runs_view")],
  store: [shop.page, (me) => has(me, "buy")],
  purchases: [shop.purchases, (me) => Boolean(me.user.org_id)],
  "test-checkout": [shop.testCheckout, (me) => Boolean(me.user.org_id)],
  selling: [selling.page, (me) => has(me, "sell")],
  sales: [(parts, me) => billing.sales(me.user.org_id), (me) => has(me, "books")],
  books: [(parts, me) => billing.books(me.user.org_id), (me) => has(me, "books")],
  orgs: [org.page, (me, parts) => isSys(me) || (me.user.role === "org_admin" && me.user.org_id === parts[1])],
  system: [system.page, isSys],
};

function isSys(me) { return me.user.sysadmin; }
function has(me, feature) { return Boolean(me.user.org_id) && (me.features || []).includes(feature); }
function isReviewer(me) { return Boolean(me.user.org_id) && (me.user.roles || []).some((r) => r === "editor" || r === "moderator"); }

async function route() {
  const [path, query] = location.hash.replace(/^#\/?/, "").split("?");
  const parts = path.split("/");
  const params = new URLSearchParams(query || "");

  if (publicRoutes[parts[0]]) return publicRoutes[parts[0]](parts, params);

  const me = state.me || (await loadMe());
  if (!me) return go("#/login");
  if (me.stage === "mfa") return authViews.mfa();
  if (me.stage === "enroll") return authViews.enroll();

  // Guided setup comes first: the person's own, then the platform's or the
  // organization's.
  const pending = ["user", "system", "org"].find((w) => me.setup?.[w]);
  if (pending) {
    if (parts[0] !== "first-run" || parts[1] !== pending) return go(`#/first-run/${pending}`);
    return firstrun.page(parts);
  }

  const r = routes[parts[0]];
  if (!r || !r[1](me, parts)) return go("#/");
  player.mount(me);
  mount(shell(me, parts, await r[0](parts, me, params)));
}

export function go(hash) {
  if (location.hash === hash) route();
  else location.hash = hash;
}

// The side bar can shrink to a rail of icons; the choice is kept on this
// device.
const RAIL_KEY = "odrerir.nav";
function railed() {
  try { return localStorage.getItem(RAIL_KEY) === "rail"; } catch { return false; }
}
function setRailed(on) {
  try { localStorage.setItem(RAIL_KEY, on ? "rail" : "full"); } catch { /* storage blocked */ }
}

// shell is the signed-in layout: navigation plus the page. Listening
// comes first (Home, Search, Your library); making, selling and running
// the organization follow.
function shell(me, parts, content) {
  const here = "#/" + parts.join("/");
  const link = (href, label, ic) => {
    const current = here === href;
    return h("a", { class: "item", href, title: label, "aria-current": current ? "page" : null },
      icon(ic, 24, current), h("span", { class: "item-label" }, label));
  };
  const section = (label) => h("p", { class: "label section" }, h("span", { class: "item-label" }, label));
  const member = Boolean(me.user.org_id);
  const org = me.user.org_id;
  const music = [
    has(me, "buy") && link("#/store", "Store", "shopping_bag"),
    member && link("#/purchases", "Orders", "receipt_long"),
    member && link("#/files", "My files", "folder"),
    isReviewer(me) && link("#/reviews", "Reviews", "rate_review"),
    has(me, "sell") && link("#/selling", "Selling", "sell"),
    me.user.role !== "org_admin" && has(me, "books") && [link("#/sales", "Sales", "point_of_sale"), link("#/books", "Books", "menu_book")],
    me.user.role !== "org_admin" && (me.features || []).includes("runs_view") && link("#/runs", "Workflow runs", "account_tree"),
  ];
  const shellEl = h("div", { class: "shell" + (railed() ? " rail" : "") });
  const collapse = h("button", { class: "icon-btn collapse", type: "button", onclick: () => {
    const on = shellEl.classList.toggle("rail");
    setRailed(on);
    showCollapse();
  } });
  const showCollapse = () => {
    const on = shellEl.classList.contains("rail");
    const label = on ? "Expand the side bar" : "Collapse the side bar";
    collapse.replaceChildren(icon(on ? "left_panel_open" : "left_panel_close"));
    collapse.setAttribute("aria-label", label);
    collapse.title = label;
    collapse.setAttribute("aria-expanded", String(!on));
  };
  showCollapse();
  const nav = h("nav", { class: "nav", "aria-label": "Main" },
    h("div", { class: "nav-head" },
      h("a", { class: "brand", href: "#/", title: "Odrerir" }, h("span", { class: "brand-mark", "aria-hidden": "true" }), h("span", { class: "brand-name" }, "Odrerir")),
      collapse,
      h("button", { class: "icon-btn nav-toggle", type: "button", "aria-expanded": "false", "aria-label": "Menu", title: "Menu",
        onclick: (e) => { const open = nav.classList.toggle("open"); e.currentTarget.setAttribute("aria-expanded", open); } }, icon("menu"))),
    h("div", { class: "links" },
      link("#/", "Home", "home"),
      member && link("#/search", "Search", "search"),
      member && link("#/library", "Your library", "library_music"),
      music.flat().some(Boolean) && section("Music"),
      music,
      org && me.user.role === "org_admin" && [
        section(me.org_name || "Organization"),
        link(`#/orgs/${org}/users`, "People", "group"),
        link(`#/orgs/${org}/workflow`, "Upload workflow", "schema"),
        link(`#/orgs/${org}/permissions`, "Permissions", "admin_panel_settings"),
        link(`#/orgs/${org}/runs`, "Workflow runs", "account_tree"),
        link(`#/orgs/${org}/store`, "Store settings", "storefront"),
        link(`#/orgs/${org}/sales`, "Sales", "point_of_sale"),
        link(`#/orgs/${org}/books`, "Books", "menu_book"),
        link(`#/orgs/${org}/settings`, "Security policy", "shield_lock"),
        link(`#/orgs/${org}/sso`, "Single sign-on", "key"),
        link(`#/orgs/${org}/backup`, "Backup and restore", "settings_backup_restore"),
        link(`#/orgs/${org}/audit`, "Activity log", "history"),
      ],
      isSys(me) && [
        section("System"),
        link("#/system/orgs", "Organizations", "domain"),
        link("#/system/admins", "System admins", "shield_person"),
        link("#/system/server", "Server settings", "dns"),
        link("#/system/storage", "Storage", "database"),
        link("#/system/backup", "Backup and restore", "settings_backup_restore"),
        link("#/system/audit", "Activity log", "history"),
      ],
      h("div", { class: "spacer" }),
      member && link(`#/people/${me.user.id}`, "Your profile", "account_circle"),
      link("#/account", "Your account", "manage_accounts"),
      h("p", { class: "small muted nav-email" }, me.user.email),
      h("button", { class: "item signout", type: "button", title: "Sign out", onclick: logout },
        icon("logout"), h("span", { class: "item-label" }, "Sign out"))));
  shellEl.append(nav, h("main", { id: "main" }, content));
  return shellEl;
}

export async function logout() {
  try { await post("/auth/logout"); } catch { /* already signed out */ }
  player.stop();
  keys.lock();
  state.me = null;
  go("#/login");
}

function home(parts, me) {
  const orgRole = { org_admin: "an administrator", user: "a member" }[me.user.role];
  const roles = [me.user.sysadmin && "a system administrator", orgRole && `${orgRole} of ${me.org_name}`].filter(Boolean);
  return [
    h("p", { class: "label" }, "By the people, for the listeners, of the artists."),
    h("h1", {}, me.user.name ? `Welcome, ${me.user.name}` : "Welcome"),
    h("p", { class: "muted" }, `You are signed in as ${roles.join(" and ")}.`),
    h("div", { class: "card stack" },
      h("h2", {}, "Your security"),
      h("p", {}, me.user.mfa ? "Two-factor authentication is on." : "Two-factor authentication is off. Turning it on protects your account if your password leaks."),
      h("a", { class: "btn", href: "#/account" }, me.user.mfa ? "Manage your account" : "Turn on two-factor authentication")),
  ];
}

window.addEventListener("hashchange", route);
route();
