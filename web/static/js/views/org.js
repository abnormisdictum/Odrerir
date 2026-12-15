// Organization administration: people, security policy, SSO and activity.
import { h, fill, form, field, toast, copyBox, date } from "../dom.js";
import { get, post, patch, put } from "../api.js";
import { state } from "../app.js";
import { backupCards } from "./server.js";
import * as wf from "./workflow.js";
import * as perms from "./permissions.js";
import * as runs from "./runs.js";
import * as billing from "./billing.js";

const roleLabel = { org_admin: "Admin", user: "Member" };

// The roles a member can hold, what each means, and the order they show in.
export const ROLES = [
  ["artist", "Artist", "Uploads music."],
  ["editor", "Editor", "Reviews uploads at editor steps of the workflow."],
  ["moderator", "Moderator", "Reviews uploads at moderation steps of the workflow."],
  ["listener", "Listener", "Buys and listens to published music."],
  ["bot", "Bot", "An automated account (coming later)."],
];

// roleChips are toggle buttons for a member's roles. Each press saves.
function roleChips(base, u, locked) {
  const has = new Set(u.roles || []);
  return h("div", { class: "chips", role: "group", "aria-label": `Roles of ${u.name || u.email}` }, ROLES.map(([id, label, help]) =>
    h("button", { type: "button", class: "chip", "data-role": id, title: help, "aria-pressed": String(has.has(id)), disabled: locked,
      onclick: async (e) => {
        const btn = e.currentTarget;
        const next = new Set(has);
        if (next.has(id)) next.delete(id); else next.add(id);
        btn.disabled = true;
        try {
          Object.assign(u, await patch(`${base}/users/${u.id}`, { roles: [...next] }));
          has.clear(); u.roles.forEach((r) => has.add(r));
          if (u.id === state.me.user.id) state.me.user.roles = u.roles;
          btn.setAttribute("aria-pressed", String(has.has(id)));
          toast(`${label} ${has.has(id) ? "given to" : "taken from"} ${u.name || u.email}.`);
        } catch (x) { toast(x.message); } finally { btn.disabled = false; }
      } }, label)));
}

// groupChips are toggle buttons for a member's own groups. Each press saves.
function groupChips(base, u, groups, locked) {
  if (!groups.length) return null;
  const has = new Set(u.groups || []);
  return h("div", { class: "chips groups", role: "group", "aria-label": `Groups of ${u.name || u.email}` }, groups.map((g) =>
    h("button", { type: "button", class: "chip", "data-group": g.id, title: g.description || null, "aria-pressed": String(has.has(g.id)), disabled: locked,
      onclick: async (e) => {
        const btn = e.currentTarget;
        const next = new Set(has);
        if (next.has(g.id)) next.delete(g.id); else next.add(g.id);
        btn.disabled = true;
        try {
          Object.assign(u, await patch(`${base}/users/${u.id}`, { groups: [...next] }));
          has.clear(); (u.groups || []).forEach((x) => has.add(x));
          btn.setAttribute("aria-pressed", String(has.has(g.id)));
          toast(`${u.name || u.email} ${has.has(g.id) ? "added to" : "taken out of"} ${g.name}.`);
        } catch (x) { toast(x.message); } finally { btn.disabled = false; }
      } }, g.name)));
}

// accessList shows, feature by feature, what a member may use. Under each
// feature they can't use is a line saying where it is restricted, for the
// admins who manage members (only they can load this).
export function accessList(access) {
  return h("ul", { class: "plain access-list" }, access.map((a) => h("li", { "data-feature": a.feature },
    h("span", { class: a.allowed ? "yes" : "no" }, a.allowed ? "✓ " : "✕ "), h("strong", {}, a.name),
    h("span", { class: "small muted" }, a.allowed ? (a.admin ? " (as an admin)" : "") : " not allowed"),
    !a.allowed && a.reason && h("p", { class: "small access-why" }, a.reason))));
}

export async function page(parts) {
  const orgID = parts[1];
  const tab = parts[2] || "users";
  const info = await get(`/orgs/${orgID}`);
  const org = info.org;
  const base = `/orgs/${orgID}`;
  const tabs = { users, workflow: wf.page, permissions: perms.page, runs: (b, o) => runs.page(o.id),
    store: billing.settings, sales: (b, o) => billing.sales(o.id), books: (b, o) => billing.books(o.id), settings, sso, backup, audit };
  const render = tabs[tab] || users;
  const here = `#/orgs/${orgID}/${tab}`;
  const tabLink = (id, label) => h("a", { class: "btn secondary small", href: `#/orgs/${orgID}/${id}`, "aria-current": here === `#/orgs/${orgID}/${id}` ? "page" : null }, label);
  return [
    h("p", { class: "label" }, org.name, org.disabled ? " (disabled)" : ""),
    state.me.user.sysadmin && h("nav", { class: "row tabs", "aria-label": "Organization" },
      tabLink("users", "People"), tabLink("workflow", "Upload workflow"), tabLink("permissions", "Permissions"), tabLink("runs", "Workflow runs"), tabLink("store", "Store settings"), tabLink("sales", "Sales"), tabLink("books", "Books"), tabLink("settings", "Security policy"), tabLink("sso", "Single sign-on"), tabLink("backup", "Backup and restore"), tabLink("audit", "Activity log")),
    await render(base, org, info),
  ];
}

export async function users(base, org) {
  const [{ users: list }, perm] = await Promise.all([get(base + "/users"), get(base + "/permissions")]);
  const groups = perm.groups.filter((g) => !g.built_in);
  const result = h("div", {});
  const showLink = (title, url) => result.replaceChildren(h("div", { class: "card stack" },
    h("h3", {}, title),
    h("p", { class: "small" }, "Send this link to the person. It works once, for 72 hours."),
    copyBox(url)));

  const table = h("tbody", {}, list.map((u) => userRow(base, u, showLink, groups)));
  return h("div", {},
    h("h1", {}, "People"),
    h("section", { class: "card" },
      h("h2", {}, "Add a person"),
      form([
        field("Email", { name: "email", type: "email", required: true }),
        field("Name", { name: "name", maxlength: 200 }),
        h("label", { class: "field" }, h("span", {}, "Access"),
          h("select", { name: "role" }, h("option", { value: "user" }, "Member"), h("option", { value: "org_admin" }, "Admin (manages this organization)"))),
        h("fieldset", { class: "stack roles-field" }, h("legend", {}, "Roles"),
          ROLES.map(([id, label, help]) => h("label", { class: "check" }, h("input", { type: "checkbox", name: "roles", value: id, checked: id === "listener" }),
            h("span", {}, h("strong", {}, label), " ", h("span", { class: "small muted" }, help))))),
      ], "Add", async (data, err, f) => {
        const roles = [...f.querySelectorAll("input[name=roles]:checked")].map((i) => i.value);
        const res = await post(base + "/users", { email: data.email, name: data.name, role: data.role, roles });
        table.prepend(userRow(base, res.user, showLink, groups));
        f.reset();
        if (org.require_sso) {
          result.replaceChildren(h("p", { class: "card" }, `${res.user.email} can now sign in with single sign-on.`));
        } else {
          showLink(`Set-password link for ${res.user.email}`, res.setup_url);
        }
      })),
    result,
    h("section", { class: "card" },
      h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, "Person"), h("th", {}, "Access"), h("th", {}, "Roles and groups"), h("th", {}, "Sign-in"), h("th", {}, ""))), table)));
}

function userRow(base, u, showLink, groups) {
  // Only system admins may change a system admin (or themselves: never).
  const locked = u.id === state.me.user.id || (u.sysadmin && !state.me.user.sysadmin);
  const row = h("tr", {},
    h("td", {}, h("div", {}, u.name || u.email), u.name && h("div", { class: "small muted" }, u.email)),
    h("td", {}, roleLabel[u.role], u.sysadmin && [" ", h("span", { class: "badge" }, "System admin")],
      u.disabled && [" ", h("span", { class: "badge off" }, "Disabled")]),
    h("td", { class: "stack-sm" }, roleChips(base, u, u.sysadmin && !state.me.user.sysadmin), groupChips(base, u, groups, u.sysadmin && !state.me.user.sysadmin)),
    h("td", { class: "small" }, [u.sso && "SSO", u.has_password && "Password", u.mfa && "2FA"].filter(Boolean).join(" · ") || "Not set up"),
    h("td", { class: "actions" }, !locked && h("details", {}, h("summary", { class: "btn secondary small" }, "Manage"),
      h("div", { class: "stack menu" },
        h("button", { class: "btn secondary small", type: "button", onclick: () => toggleAccess(base, u, row) }, "What they may use"),
        h("button", { class: "btn secondary small", type: "button", onclick: async () => {
          const role = u.role === "org_admin" ? "user" : "org_admin";
          Object.assign(u, await patch(`${base}/users/${u.id}`, { role }));
          row.replaceWith(userRow(base, u, showLink, groups));
        } }, u.role === "org_admin" ? "Make member" : "Make admin"),
        h("button", { class: "btn secondary small", type: "button", onclick: async () => {
          const res = await post(`${base}/users/${u.id}/reset-password`);
          showLink(`New set-password link for ${u.email}`, res.setup_url);
          toast(`${u.email} was signed out everywhere.`);
        } }, "Reset password"),
        u.mfa && h("button", { class: "btn secondary small", type: "button", onclick: async () => {
          await post(`${base}/users/${u.id}/reset-mfa`);
          u.mfa = false;
          row.replaceWith(userRow(base, u, showLink, groups));
          toast(`Two-factor authentication removed for ${u.email}.`);
        } }, "Remove 2FA (lost phone)"),
        h("button", { class: "btn danger small", type: "button", onclick: async () => {
          Object.assign(u, await patch(`${base}/users/${u.id}`, { disabled: !u.disabled }));
          row.replaceWith(userRow(base, u, showLink, groups));
        } }, u.disabled ? "Enable" : "Disable")))));
  return row;
}

// toggleAccess opens or closes a row under a member that explains what
// they may use, and where anything they can't use is restricted.
async function toggleAccess(base, u, row) {
  row.querySelector("details")?.removeAttribute("open");
  const open = row.nextElementSibling;
  if (open?.classList.contains("access-row")) { open.remove(); return; }
  const cellEl = h("td", { colspan: 5 }, h("p", { class: "small muted" }, "Loading…"));
  row.after(h("tr", { class: "access-row" }, cellEl));
  try {
    const { access } = await get(`${base}/users/${u.id}/access`);
    fill(cellEl, h("h3", {}, `What ${u.name || u.email} may use`), accessList(access));
  } catch (e) { fill(cellEl, h("p", { class: "small" }, e.message)); }
}

function check(name, label, help, checked) {
  return h("label", { class: "check" }, h("input", { type: "checkbox", name, checked }),
    h("span", {}, h("strong", {}, label), h("br"), h("span", { class: "small muted" }, help)));
}

// replication explains, and lets an admin choose, the backup copy.
function replication(org, info) {
  if (info.replicate_by_system) {
    return h("p", { class: "small muted" }, "A system administrator requires a backup copy of every organization's files, so this organization's files are copied to the backup store.");
  }
  if (!info.backup_available && !org.replicate) {
    return h("p", { class: "small muted" }, "Backup copies are not available yet: a system administrator needs to set up a backup store first.");
  }
  return check("replicate", "Keep a backup copy of our files",
    "Every file is also stored on a separate backup server. If the main storage is down, files are read from the backup.", org.replicate);
}

async function settings(base, org, info) {
  return h("div", {},
    h("h1", {}, "Security policy"),
    h("section", { class: "card" },
      form([
        field("Organization name", { name: "name", value: org.name, required: true, maxlength: 200 }),
        check("require_mfa", "Require two-factor authentication",
          "Everyone signing in with a password must use an authenticator app. People without one set it up at their next sign-in.", org.require_mfa),
        check("require_sso", "Require single sign-on",
          "Passwords stop working for everyone in this organization; they must sign in through your identity provider. Set up single sign-on first.", org.require_sso),
        replication(org, info),
        check("open_registration", "Let people sign up by themselves",
          "Anyone with the join link below can make an account. New accounts can only listen and buy; give them more roles under People. Not available while single sign-on is required.", org.open_registration),
        h("div", { class: "small" }, h("p", { class: "muted" }, "Join link:"), copyBox(`${location.origin}/#/join/${org.slug}`)),
      ], "Save policy", async (data) => {
        const body = { name: data.name, require_mfa: data.require_mfa === "on", require_sso: data.require_sso === "on",
          open_registration: data.open_registration === "on" };
        if (!info.replicate_by_system && (info.backup_available || org.replicate)) body.replicate = data.replicate === "on";
        Object.assign(org, (await patch(base, body)));
        toast("Policy saved.");
      })));
}

export async function sso(base) {
  const cur = await get(base + "/sso");
  const p = cur.provider || {};
  return h("div", {},
    h("h1", {}, "Single sign-on"),
    h("section", { class: "card stack" },
      h("p", {}, "Connect an OpenID Connect identity provider such as Microsoft Entra ID, Google Workspace, Okta or Keycloak. People who sign in through it get a member account in this organization the first time."),
      h("p", { class: "small" }, "Register this redirect address with your provider:"),
      copyBox(cur.redirect_url),
      form([
        field("Issuer address", { name: "issuer", type: "url", required: true, value: p.issuer || "", placeholder: "https://login.example.com/realms/acme" }),
        field("Client ID", { name: "client_id", required: true, value: p.client_id || "" }),
        field(cur.configured ? "Client secret (leave empty to keep the saved one)" : "Client secret", { name: "client_secret", type: "password", required: !cur.configured, autocomplete: "off" }),
        check("enabled", "Enabled", "Show and allow sign-in through this provider.", p.enabled),
      ], "Save", async (data) => {
        await put(base + "/sso", { issuer: data.issuer, client_id: data.client_id, client_secret: data.client_secret, enabled: data.enabled === "on" });
        toast("Single sign-on saved.");
      })));
}

async function backup(base) {
  return h("div", {}, h("h1", {}, "Backup and restore"), backupCards(base));
}

export function auditTable(events) {
  return h("table", {},
    h("thead", {}, h("tr", {}, h("th", {}, "When"), h("th", {}, "Who"), h("th", {}, "What"), h("th", {}, "Detail"), h("th", {}, "Address"))),
    h("tbody", {}, events.map((e) => h("tr", {},
      h("td", { class: "small" }, date(e.at)), h("td", {}, e.actor || "—"), h("td", { class: "mono" }, e.action),
      h("td", {}, e.target), h("td", { class: "small" }, e.ip)))));
}

async function audit(base) {
  const { events } = await get(base + "/audit");
  return h("div", {}, h("h1", {}, "Activity log"), h("p", { class: "muted" }, "The latest 200 events. Entries cannot be edited or deleted."),
    h("section", { class: "card" }, auditTable(events)));
}
