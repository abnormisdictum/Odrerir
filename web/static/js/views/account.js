// The signed-in user's own account: profile, appearance, password,
// two-factor authentication and sessions.
import { h, form, field, toast, date } from "../dom.js";
import { get, post, patch, del } from "../api.js";
import { THEMES, ACCENTS, apply } from "../theme.js";
import { state, logout } from "../app.js";
import { totpSetup, recoveryCodes } from "./auth.js";

export async function page() {
  const me = state.me;
  return [
    h("h1", {}, "Your account"),
    profileCard(me),
    appearanceCard(me),
    me.user.has_password && passwordCard(),
    mfaCard(me),
    await sessionsCard(),
  ];
}

export function profileCard(me) {
  return h("section", { class: "card" },
    h("h2", {}, "Profile"),
    form([
      field("Name", { name: "name", value: me.user.name, maxlength: 200, autocomplete: "name" }),
      h("p", { class: "small muted" }, "Email: ", me.user.email),
    ], "Save", async ({ name }) => {
      await patch("/me", { name });
      me.user.name = name;
      toast("Saved.");
    }));
}

export function appearanceCard(me) {
  const save = async (change) => {
    Object.assign(me.user, change);
    apply(me.user.theme, me.user.accent);
    await patch("/me", change);
  };
  const themeButtons = THEMES.map(([id, label]) => h("button", {
    type: "button", "aria-pressed": String(me.user.theme === id),
    onclick: async (e) => {
      themeButtons.forEach((b) => b.setAttribute("aria-pressed", String(b === e.currentTarget)));
      await save({ theme: id });
    },
  }, label));
  const swatches = ACCENTS.map(([id, label]) => h("button", {
    type: "button", class: "swatch", "data-accent": id, title: label, "aria-label": label,
    "aria-pressed": String(me.user.accent === id),
    onclick: async (e) => {
      swatches.forEach((b) => b.setAttribute("aria-pressed", String(b === e.currentTarget)));
      await save({ accent: id });
    },
  }));
  return h("section", { class: "card stack" },
    h("h2", {}, "Appearance"),
    h("p", { class: "label" }, "Theme"),
    h("div", { class: "segmented", role: "group", "aria-label": "Theme" }, themeButtons),
    h("p", { class: "label" }, "Accent colour"),
    h("div", { class: "swatches", role: "group", "aria-label": "Accent colour" }, swatches));
}

function passwordCard() {
  return h("section", { class: "card" },
    h("h2", {}, "Password"),
    form([
      field("Current password", { name: "current", type: "password", required: true, autocomplete: "current-password" }),
      field("New password (12+ characters)", { name: "new", type: "password", required: true, minlength: 12, maxlength: 256, autocomplete: "new-password" }),
    ], "Change password", async (data, err, f) => {
      await post("/me/password", data);
      f.reset();
      toast("Password changed. Your other sessions were signed out.");
    }));
}

export function mfaCard(me) {
  const body = h("div", { class: "stack" });
  const card = h("section", { class: "card stack" }, h("h2", {}, "Two-factor authentication"), body);
  const render = () => {
    body.replaceChildren();
    if (!me.user.mfa) {
      body.append(
        h("p", {}, "Off. With it on, signing in needs a code from your phone as well as your password."),
        h("button", { class: "btn", type: "button", onclick: async () => {
          body.replaceChildren(await totpSetup((codes) => {
            me.user.mfa = true;
            body.replaceChildren(recoveryCodes(codes, render));
          }));
        } }, "Turn on"));
      return;
    }
    body.append(h("p", {}, h("span", { class: "badge" }, "On"), " Signing in asks for a code from your authenticator app."));
    body.append(h("details", {}, h("summary", {}, "Get new recovery codes"),
      form([field("Current code from your app", { name: "code", required: true, autocomplete: "one-time-code" })],
        "Make new codes", async ({ code }) => {
          const res = await post("/me/mfa/recovery-codes", { code });
          body.replaceChildren(recoveryCodes(res.recovery_codes, render));
        })));
    if (!me.mfa_required) {
      body.append(h("details", {}, h("summary", {}, "Turn off"),
        form([field("Current code from your app", { name: "code", required: true, autocomplete: "one-time-code" })],
          "Turn off two-factor authentication", async ({ code }) => {
            await post("/me/mfa/totp/disable", { code });
            me.user.mfa = false;
            toast("Two-factor authentication is off.");
            render();
          })));
    } else {
      body.append(h("p", { class: "small muted" }, "Your organization or role requires it, so it cannot be turned off."));
    }
  };
  render();
  return card;
}

async function sessionsCard() {
  const { sessions, current } = await get("/me/sessions");
  const rows = sessions.map((s) => h("tr", {},
    h("td", {}, s.user_agent ? s.user_agent.slice(0, 80) : "Unknown browser", s.id === current && h("span", { class: "badge" }, " This browser")),
    h("td", {}, s.ip),
    h("td", {}, date(s.last_seen_at)),
    h("td", { class: "actions" }, h("button", { class: "btn secondary small", type: "button", onclick: async (e) => {
      await del("/me/sessions/" + s.id);
      if (s.id === current) return logout();
      e.currentTarget.closest("tr").remove();
      toast("Signed out that session.");
    } }, "Sign out"))));
  return h("section", { class: "card" },
    h("h2", {}, "Where you are signed in"),
    h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, "Browser"), h("th", {}, "Address"), h("th", {}, "Last active"), h("th", {}))),
      h("tbody", {}, rows)));
}
