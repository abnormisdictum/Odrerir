// Guided first-run setup: for each person, for an organization's first
// admin, and for the platform's first system administrator. Each step
// reuses the cards of the normal settings pages, so there is one way to
// change each setting.
import { h, mount, form, field, toast } from "../dom.js";
import { get, post, patch } from "../api.js";
import { state, logout, go, loadMe } from "../app.js";
import { profileCard, appearanceCard, mfaCard } from "./account.js";
import { loadServer, addressCard, securityCard, backupStoreCard, backupCards } from "./server.js";
import * as org from "./org.js";
import { keyCard } from "./files.js";
import { remote } from "../crypto/keys.js";

// wizard shows steps one at a time. Each step is { title, intro, body },
// where body(next) returns what to show and calls next() when done (or
// the person presses Continue). A step marked form: true moves on only
// through its own form's button.
function wizard(title, steps, finish) {
  let i = 0;
  const show = async () => {
    const s = steps[i];
    const next = async () => {
      if (i < steps.length - 1) { i++; await show(); } else { await finish(); }
    };
    const body = h("div", { class: "step-body stack" }, await s.body(next));
    mount(h("div", { class: "wizard" }, h("div", { class: "stack" },
      h("a", { class: "brand", href: "#/" }, h("span", { class: "brand-mark", "aria-hidden": "true" }), h("span", { class: "brand-name" }, "Odrerir")),
      h("p", { class: "label" }, title),
      h("ol", { class: "steps", "aria-label": "Steps" }, steps.map((x, n) =>
        h("li", { class: n < i ? "done" : null, "aria-current": n === i ? "step" : null }, x.title))),
      h("h1", {}, s.title),
      s.intro && h("p", { class: "muted" }, s.intro),
      body,
      h("div", { class: "row" },
        i > 0 && h("button", { class: "btn secondary", type: "button", onclick: async () => { i--; await show(); } }, "Back"),
        !s.form && h("button", { class: "btn", type: "button", onclick: next }, i < steps.length - 1 ? (s.skip ? "Skip" : "Continue") : "Finish"),
        h("span", { class: "spacer" }),
        h("button", { class: "btn secondary small", type: "button", onclick: logout }, "Sign out")))));
    window.scrollTo(0, 0);
  };
  return show();
}

async function done(what) {
  await post(`/me/setup-done/${what}`);
  state.me = null;
  await loadMe();
  go("#/");
}

// user is everyone's first sign-in: name, look, and two-factor.
async function user() {
  const me = state.me;
  const needsKey = me.user.org_id && !(await remote());
  return wizard("Welcome to Odrerir", [
    { title: "You", form: true, intro: "How should Odrerir greet you?", body: (next) => [
      form([
        field("Your name", { name: "name", value: me.user.name, maxlength: 200, autocomplete: "name", required: true }),
        h("p", { class: "small muted" }, "Signed in as ", me.user.email),
      ], "Save and continue", async ({ name }) => {
        await patch("/me", { name });
        me.user.name = name;
        await next();
      })] },
    { title: "Look", intro: "Pick a theme and an accent colour. You can change them later under Your account.",
      body: () => appearanceCard(me) },
    { title: "Security", intro: "Two-factor authentication keeps your account safe even if your password leaks.",
      body: () => [mfaCard(me), h("p", { class: "small muted" }, me.user.mfa ? "All set." : "You can also do this later under Your account.")] },
    needsKey && { title: "Encryption", skip: true, intro: "Your files are encrypted with a key only you can unlock. You can also do this later under My files.",
      body: (next) => keyCard(next) },
  ].filter(Boolean), () => done("user"));
}

// system is the first system administrator's platform setup.
async function system() {
  const [cur, policy] = await Promise.all([loadServer(), get("/system/settings")]);
  return wizard("Set up the platform", [
    { title: "Certificate", form: true, intro: "The certificate proves to browsers that they reached the real server at your base URL.",
      body: (next) => addressCard(cur, next, "Save and continue") },
    { title: "Security", form: true, intro: "Odrerir protects every connection against future quantum computers.",
      body: (next) => securityCard(cur, policy, next, "Save and continue") },
    { title: "Storage", form: true, intro: "Music files are stored on this server. A second copy elsewhere keeps them safe if a disk fails.",
      body: (next) => backupStoreCard(cur, policy, next, "Save and continue") },
    { title: "First organization", skip: true, intro: "An organization is a label, collective or group of artists, with its own admins and members. You can add more later.",
      body: (next) => firstOrg(next) },
    { title: "Backup", intro: "Download your settings now, so you can restore them if this server is lost.",
      body: () => backupCards("/system").slice(0, 1) },
  ], () => done("system"));
}

function firstOrg(next) {
  const result = h("div", {});
  return [form([
    field("Name", { name: "name", required: true, maxlength: 200 }),
    field("Short name (used for single sign-on)", { name: "slug", required: true, pattern: "[a-z0-9][a-z0-9\\-]{1,62}", placeholder: "my-label" }),
    field("Its admin's email", { name: "admin_email", type: "email", required: true }),
    field("Its admin's name", { name: "admin_name", maxlength: 200 }),
  ], "Create", async (data, err, f) => {
    const res = await post("/orgs", data);
    f.reset();
    result.replaceChildren(h("div", { class: "card stack" },
      h("h3", {}, `${res.org.name} is ready`),
      h("p", { class: "small" }, `Send this set-password link to ${res.admin.email}. It works once, for 72 hours. Their own guided setup starts when they sign in.`),
      h("div", { class: "copybox" }, h("input", { type: "text", readonly: true, value: res.setup_url }))));
    toast("Organization created.");
  }), result];
}

// orgSetup is an organization's first admin setting it up.
async function orgSetup() {
  const id = state.me.user.org_id;
  const base = `/orgs/${id}`;
  const info = await get(base);
  const o = info.org;
  const canReplicate = info.backup_available && !info.replicate_by_system;
  return wizard(`Set up ${o.name}`, [
    { title: "Policy", form: true, intro: "Name your organization and choose how strict sign-in is.", body: (next) => form([
      field("Organization name", { name: "name", value: o.name, required: true, maxlength: 200 }),
      h("label", { class: "check" }, h("input", { type: "checkbox", name: "require_mfa", checked: o.require_mfa }),
        h("span", {}, h("strong", {}, "Require two-factor authentication"), h("br"),
          h("span", { class: "small muted" }, "Everyone signing in with a password must also use an authenticator app."))),
      canReplicate && h("label", { class: "check" }, h("input", { type: "checkbox", name: "replicate", checked: o.replicate }),
        h("span", {}, h("strong", {}, "Keep a backup copy of our files"), h("br"),
          h("span", { class: "small muted" }, "Every file is also stored on a separate backup server, and read from there if the main storage is down."))),
    ], "Save and continue", async (data) => {
      const body = { name: data.name, require_mfa: data.require_mfa === "on" };
      if (canReplicate) body.replicate = data.replicate === "on";
      Object.assign(o, await patch(base, body));
      await next();
    }) },
    { title: "Single sign-on", skip: true, intro: "Optional: let people sign in with your existing accounts (Microsoft, Google, Okta, Keycloak and others). You can require it later under Security policy.",
      body: () => org.sso(base) },
    { title: "People", skip: true, intro: "Add the people in your organization. Each gets a set-password link to send them.",
      body: () => org.users(base, o) },
  ], () => done("org"));
}

// page picks the setup to show for #/first-run/{user|system|org}.
export async function page(parts) {
  const run = { user, system, org: orgSetup }[parts[1]];
  if (!run) return go("#/");
  await run();
}
