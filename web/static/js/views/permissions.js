// Permissions: for each feature, each group allows it, denies it or has no
// say. A person may use a feature when one of their groups allows it and
// none denies it, so a restriction anywhere wins. Admins may always use
// every feature.
import { h, fill, form, field, toast } from "../dom.js";
import { get, put, post, patch, del } from "../api.js";

// norm gives the same text for the same grants, whatever the key order.
const norm = (g) => JSON.stringify(Object.keys(g).sort().map((f) =>
  [f, Object.entries(g[f] || {}).sort(([a], [b]) => a.localeCompare(b))]));

const CHOICES = [["", "No say"], ["allow", "Allow"], ["deny", "Deny"]];

// cell is the allow / deny / no say choice for one feature and group.
function cell(f, g, grants, onchange) {
  const value = grants[f.id]?.[g.key] || "";
  return h("select", { class: `perm-choice ${value || "none"}`, "aria-label": `${f.name}: ${g.name}`,
    onchange: (e) => {
      const v = e.target.value;
      grants[f.id] = { ...(grants[f.id] || {}) };
      if (v) grants[f.id][g.key] = v; else delete grants[f.id][g.key];
      onchange();
    } }, CHOICES.map(([v, label]) => h("option", { value: v, selected: v === value }, label)));
}

function head(groups) {
  return h("thead", {}, h("tr", {}, h("th", {}, "Feature"), groups.map((g) =>
    h("th", { class: "center-col", title: g.description || null }, g.name,
      h("div", { class: "small muted count" }, `${g.members} ${g.members === 1 ? "person" : "people"}`)))));
}

// grid is the table of features against groups.
function grid(cur, grants, onchange) {
  return h("div", { class: "table-scroll" }, h("table", { class: "perm-table" }, head(cur.groups),
    h("tbody", {}, cur.features.map((f) => h("tr", {},
      h("td", {}, h("strong", {}, f.name), h("div", { class: "small muted" }, f.description)),
      cur.groups.map((g) => h("td", { class: "center-col" }, cell(f, g, grants, onchange))))))));
}

// groupRow lets an admin rename or delete one of the organization's groups.
function groupRow(base, g, reload) {
  return h("li", { class: "row between group-row" },
    h("div", {}, h("strong", {}, g.name), " ", h("span", { class: "small muted" }, `${g.members} ${g.members === 1 ? "person" : "people"}`),
      g.description && h("div", { class: "small muted" }, g.description)),
    h("div", { class: "row" },
      h("button", { class: "btn secondary small", type: "button", onclick: async () => {
        const name = prompt("New name for the group", g.name);
        if (name === null) return;
        try { await patch(`${base}/groups/${g.id}`, { name, description: g.description }); toast("Group renamed."); reload(); }
        catch (e) { toast(e.message); }
      } }, "Rename"),
      h("button", { class: "btn danger small", type: "button", onclick: async () => {
        if (!confirm(`Delete the group ${g.name}? Its members stay, but lose what the group allowed or denied.`)) return;
        try { await del(`${base}/groups/${g.id}`); toast("Group deleted."); reload(); }
        catch (e) { toast(e.message); }
      } }, "Delete")));
}

// ownGroups lists the organization's own groups and adds new ones.
function ownGroups(base, cur, reload) {
  const own = cur.groups.filter((g) => !g.built_in);
  return h("section", { class: "card stack" },
    h("h2", {}, "Your own groups"),
    h("p", { class: "small muted" }, "Besides the built-in roles you can make groups of your own, such as \"Interns\" or \"Label partners\". Put people in them on the People page."),
    own.length ? h("ul", { class: "plain stack" }, own.map((g) => groupRow(base, g, reload))) : h("p", { class: "small muted" }, "No groups of your own yet."),
    form([
      field("Name", { name: "name", required: true, maxlength: 60 }),
      field("Description (optional)", { name: "description", maxlength: 300 }),
    ], "Add group", async (data) => {
      await post(base + "/groups", { name: data.name, description: data.description });
      toast(`Group ${data.name} added.`);
      reload();
    }));
}

export async function page(base) {
  const root = h("div", { class: "stack" });
  const reload = async () => fill(root, await build(base, reload));
  await reload();
  return root;
}

async function build(base, reload) {
  const cur = await get(base + "/permissions");
  let grants = structuredClone(cur.grants);
  const save = h("button", { class: "btn", type: "button", disabled: true }, "Save permissions");
  const table = h("div", {});
  const render = () => {
    save.disabled = norm(grants) === norm(cur.grants);
    fill(table, grid(cur, grants, render));
  };
  save.addEventListener("click", async () => {
    save.disabled = true;
    try {
      const res = await put(base + "/permissions", { grants });
      cur.grants = res.grants;
      grants = structuredClone(res.grants);
      toast("Permissions saved. They apply right away.");
    } catch (e) { toast(e.message); }
    render();
  });
  render();
  return [
    h("h1", {}, "Permissions"),
    h("p", { class: "muted" }, "For each feature, a group can allow it, deny it or have no say. A person may use a feature when one of their groups allows it and none of them denies it: a deny always wins. Admins may always use everything."),
    h("section", { class: "card stack" }, table,
      h("div", { class: "row" }, save,
        h("button", { class: "btn secondary", type: "button", onclick: () => { grants = structuredClone(cur.defaults); render(); } }, "Back to the defaults"))),
    ownGroups(base, cur, reload),
  ];
}
