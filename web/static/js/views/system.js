// System administration: organizations, system admins, platform policy, activity.
import { h, form, field, toast, copyBox, date } from "../dom.js";
import { get, post, patch, put } from "../api.js";
import { state } from "../app.js";
import { auditTable } from "./org.js";

export async function page(parts) {
  const tabs = { orgs, admins, settings, storage, audit };
  return (tabs[parts[1]] || orgs)();
}

async function orgs() {
  const { orgs: list } = await get("/orgs");
  const result = h("div", {});
  const row = (o) => {
    const tr = h("tr", {},
      h("td", {}, h("div", {}, o.name), h("div", { class: "small muted mono" }, o.slug)),
      h("td", { class: "small" }, [o.require_mfa && "2FA required", o.require_sso && "SSO required"].filter(Boolean).join(" · ") || "—",
        o.disabled && [" ", h("span", { class: "badge off" }, "Disabled")]),
      h("td", { class: "small" }, date(o.created_at)),
      h("td", { class: "actions" },
        h("a", { class: "btn secondary small", href: `#/orgs/${o.id}/users` }, "Open"), " ",
        h("button", { class: "btn danger small", type: "button", onclick: async () => {
          await post(`/orgs/${o.id}/disabled`, { disabled: !o.disabled });
          o.disabled = !o.disabled;
          tr.replaceWith(row(o));
        } }, o.disabled ? "Enable" : "Disable")));
    return tr;
  };
  const tbody = h("tbody", {}, list.map(row));
  return h("div", {},
    h("h1", {}, "Organizations"),
    h("section", { class: "card" },
      h("h2", {}, "Add an organization"),
      form([
        field("Name", { name: "name", required: true, maxlength: 200 }),
        field("Short name (used for SSO sign-in)", { name: "slug", required: true, pattern: "[a-z0-9][a-z0-9\\-]{1,62}", placeholder: "my-label" }),
        field("First admin's email", { name: "admin_email", type: "email", required: true }),
        field("First admin's name", { name: "admin_name", maxlength: 200 }),
      ], "Create", async (data, err, f) => {
        const res = await post("/orgs", data);
        tbody.prepend(row(res.org));
        f.reset();
        result.replaceChildren(h("div", { class: "card stack" },
          h("h3", {}, `Set-password link for ${res.admin.email}`),
          h("p", { class: "small" }, "Send this to the organization's admin. It works once, for 72 hours."),
          copyBox(res.setup_url)));
      })),
    result,
    h("section", { class: "card" }, h("table", {},
      h("thead", {}, h("tr", {}, h("th", {}, "Organization"), h("th", {}, "Policy"), h("th", {}, "Created"), h("th", {}))), tbody)));
}

async function admins() {
  const [{ users }, { orgs: orgList }] = await Promise.all([get("/system/admins"), get("/orgs")]);
  const orgName = Object.fromEntries(orgList.map((o) => [o.id, o.name]));
  const result = h("div", {});
  const row = (u) => {
    const tr = h("tr", {},
      h("td", {}, u.name || u.email, h("div", { class: "small muted" }, u.email)),
      h("td", { class: "small" }, membership(u, orgList, orgName)),
      h("td", { class: "small" }, u.mfa ? "2FA on" : "2FA at next sign-in", u.disabled && [" ", h("span", { class: "badge off" }, "Disabled")]),
      h("td", { class: "actions" }, u.id !== state.me.user.id && h("button", { class: "btn danger small", type: "button", onclick: async () => {
        await patch(`/system/admins/${u.id}`, { disabled: !u.disabled });
        u.disabled = !u.disabled;
        tr.replaceWith(row(u));
      } }, u.disabled ? "Enable" : "Disable")));
    return tr;
  };
  const tbody = h("tbody", {}, users.map(row));
  return h("div", {},
    h("h1", {}, "System admins"),
    h("p", { class: "muted" }, "System admins manage every organization. They always use two-factor authentication, never single sign-on. A system admin can also be a member or admin of one organization."),
    h("section", { class: "card" },
      h("h2", {}, "Add a system admin"),
      form([field("Email", { name: "email", type: "email", required: true }), field("Name", { name: "name", maxlength: 200 })],
        "Add", async (data, err, f) => {
          const res = await post("/system/admins", data);
          tbody.append(row(res.user));
          f.reset();
          result.replaceChildren(h("div", { class: "card stack" }, h("h3", {}, `Set-password link for ${res.user.email}`), copyBox(res.setup_url)));
        })),
    result,
    h("section", { class: "card" }, h("table", {}, tbody)));
}

// membership lets a system admin also belong to one organization.
function membership(u, orgList, orgName) {
  const label = h("span", {}, u.org_id ? `${orgName[u.org_id] || "?"} (${u.role === "org_admin" ? "admin" : "member"})` : "No organization");
  const orgSel = h("select", { name: "org_id", "aria-label": "Organization" },
    h("option", { value: "" }, "No organization"),
    orgList.map((o) => h("option", { value: o.id, selected: o.id === u.org_id }, o.name)));
  const roleSel = h("select", { name: "role", "aria-label": "Role" },
    h("option", { value: "user", selected: u.role !== "org_admin" }, "Member"),
    h("option", { value: "org_admin", selected: u.role === "org_admin" }, "Admin"));
  return h("details", {}, h("summary", {}, label),
    form([orgSel, roleSel], "Save", async ({ org_id, role }) => {
      await put(`/system/admins/${u.id}/membership`, { org_id, role });
      Object.assign(u, { org_id: org_id || null, role: org_id ? role : "" });
      label.textContent = org_id ? `${orgName[org_id]} (${role === "org_admin" ? "admin" : "member"})` : "No organization";
      toast("Membership saved.");
      if (u.id === state.me.user.id) location.reload();
    }));
}

async function settings() {
  const s = await get("/system/settings");
  return h("div", {},
    h("h1", {}, "Security policy"),
    h("section", { class: "card" },
      form([
        h("label", { class: "check" }, h("input", { type: "checkbox", name: "require_mfa", checked: s.require_mfa }),
          h("span", {}, h("strong", {}, "Require two-factor authentication for everyone"), h("br"),
            h("span", { class: "small muted" }, "Applies to every organization, on top of their own policy. Single sign-on users are covered by their identity provider."))),
        h("p", { class: "small muted" }, "To require single sign-on for an organization, open it from Organizations and use its security policy."),
        h("label", { class: "check" }, h("input", { type: "checkbox", name: "replicate_all", checked: s.replicate_all }),
          h("span", {}, h("strong", {}, "Keep a backup copy of every organization's files"), h("br"),
            h("span", { class: "small muted" }, "Needs a backup store (see Storage). When off, each organization's admins can still choose it for their own files."))),
      ], "Save policy", async (data) => {
        await put("/system/settings", { require_mfa: data.require_mfa === "on", replicate_all: data.replicate_all === "on" });
        toast("Policy saved.");
      })));
}

// storage shows where files are kept and whether each store answers.
async function storage() {
  const s = await get("/system/storage");
  const status = (t) => !t.configured ? "Not set up" : t.ok ? "Working" : "Not reachable";
  const result = h("p", { class: "small" });
  return h("div", {},
    h("h1", {}, "Storage"),
    h("section", { class: "card" }, h("table", {}, h("tbody", {},
      h("tr", {}, h("th", {}, "Main store"), h("td", {}, status(s.main)), h("td", { class: "small mono" }, s.main.endpoint || "")),
      h("tr", {}, h("th", {}, "Backup store"), h("td", {}, status(s.backup)), h("td", { class: "small mono" }, s.backup.endpoint || "")),
      h("tr", {}, h("th", {}, "Backup copies waiting"), h("td", { colspan: 2 }, String(s.pending_copies)))))),
    h("section", { class: "card stack" },
      h("p", { class: "small muted" }, "Writes, reads back and deletes a small test file in each store."),
      h("div", {}, h("button", { class: "btn secondary", type: "button", onclick: async (e) => {
        const btn = e.currentTarget;
        btn.disabled = true;
        try {
          const r = await post("/system/storage/test");
          result.textContent = Object.entries(r).map(([k, v]) => `${k === "main" ? "Main" : "Backup"} store: ${v}`).join(". ");
        } catch (x) {
          result.textContent = x.message;
        } finally { btn.disabled = false; }
      } }, "Test storage")),
      result),
    h("p", { class: "small muted" }, "How to add storage servers or a backup store is described in the README, under Storage."));
}

async function audit() {
  const { events } = await get("/system/audit");
  return h("div", {}, h("h1", {}, "Activity log"), h("p", { class: "muted" }, "The latest 200 events across the platform."),
    h("section", { class: "card" }, auditTable(events)));
}
