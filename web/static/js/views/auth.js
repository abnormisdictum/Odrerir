// Sign-in, second factor, enrolment, set-password and first-run pages.
import { h, mount, form, field, toast } from "../dom.js";
import { get, post, ApiError } from "../api.js";
import { go, loadMe, logout, state } from "../app.js";

function centered(...children) {
  mount(h("div", { class: "center" }, h("div", { class: "card stack" },
    h("a", { class: "brand", href: "#/" }, h("span", { class: "brand-mark", "aria-hidden": "true" }), h("span", { class: "brand-name" }, "Odrerir")),
    h("p", { class: "tagline" }, "By the people, for the listeners, of the artists."),
    children)));
}

// afterSignIn reloads the user and goes to the right page for their stage.
async function afterSignIn() {
  state.me = null;
  await loadMe();
  go("#/");
}

export async function login(parts, params) {
  const ssoForm = form([field("Organization short name", { name: "slug", required: true, autocomplete: "organization", pattern: "[a-z0-9][a-z0-9\\-]{1,62}" })],
    "Continue with single sign-on", ({ slug }) => { location.href = `/api/v1/auth/sso/${encodeURIComponent(slug)}/start`; }, { block: true });

  const pwForm = form([
    field("Email", { name: "email", type: "email", required: true, autocomplete: "username" }),
    field("Password", { name: "password", type: "password", required: true, autocomplete: "current-password" }),
  ], "Sign in", async (data, err) => {
    try {
      await post("/auth/login", data);
      await afterSignIn();
    } catch (e) {
      if (e instanceof ApiError && e.body.sso) {
        ssoForm.querySelector("input").value = e.body.sso;
        err.textContent = e.message + " Use the button below.";
        return;
      }
      throw e;
    }
  }, { block: true });

  const needed = await get("/auth/bootstrap").catch(() => ({}));
  if (needed.needed) return go("#/bootstrap");
  centered(
    h("h1", {}, "Sign in"),
    params.get("error") === "sso" && h("p", { class: "error", role: "alert" }, "Single sign-on did not work. Try again, or ask your administrator."),
    pwForm,
    h("p", { class: "divider" }, "or"),
    ssoForm);
}

export function mfa() {
  centered(
    h("h1", {}, "Two-factor check"),
    h("p", { class: "muted" }, "Enter the 6-digit code from your authenticator app, or one of your recovery codes."),
    form([field("Code", { name: "code", required: true, autocomplete: "one-time-code", inputmode: "text", autofocus: true, maxlength: 24 })],
      "Verify", async ({ code }) => { await post("/auth/mfa", { code }); await afterSignIn(); }, { block: true,
        extra: h("button", { class: "btn secondary", type: "button", onclick: logout }, "Cancel") }));
}

// totpSetup is shared by forced enrolment and the account page.
export async function totpSetup(onDone) {
  const begin = await post("/me/mfa/totp/begin");
  return h("div", { class: "stack" },
    h("p", {}, "1. Scan this code with an authenticator app (for example Aegis, 2FAS, Google Authenticator or 1Password)."),
    h("img", { class: "qr", src: begin.qr, alt: "QR code for your authenticator app" }),
    h("details", {}, h("summary", { class: "small" }, "Can't scan? Enter the key by hand"),
      h("p", { class: "mono" }, begin.secret.replace(/(.{4})/g, "$1 ").trim())),
    h("p", {}, "2. Enter the 6-digit code the app shows."),
    form([field("Code", { name: "code", required: true, autocomplete: "one-time-code", inputmode: "numeric", maxlength: 6, pattern: "[0-9]{6}" })],
      "Turn on", async ({ code }) => {
        const res = await post("/me/mfa/totp/confirm", { code });
        onDone(res.recovery_codes);
      }));
}

// recoveryCodes shows the one-time list of recovery codes.
export function recoveryCodes(codes, next) {
  return h("div", { class: "stack" },
    h("h2", {}, "Save your recovery codes"),
    h("p", {}, "Each code works once, if you lose your phone. Store them somewhere safe, such as a password manager. They will not be shown again."),
    h("div", { class: "codes mono" }, codes.map((c) => h("span", {}, c))),
    h("div", { class: "row" },
      h("button", { class: "btn secondary", type: "button", onclick: async () => {
        await navigator.clipboard.writeText(codes.join("\n")); toast("Copied.");
      } }, "Copy codes"),
      h("button", { class: "btn", type: "button", onclick: next }, "I saved them")));
}

export async function enroll() {
  const box = h("div", {});
  centered(
    h("h1", {}, "Set up two-factor authentication"),
    h("p", { class: "muted" }, "Your organization requires a second step when you sign in."),
    box,
    h("button", { class: "btn secondary", type: "button", onclick: logout }, "Sign out"));
  box.append(await totpSetup((codes) => box.replaceChildren(recoveryCodes(codes, afterSignIn))));
}

export function setup(parts) {
  const token = parts[1] || "";
  history.replaceState(null, "", "#/setup"); // keep the token out of history
  centered(
    h("h1", {}, "Choose your password"),
    h("p", { class: "muted" }, "Use at least 12 characters. A few unrelated words make a strong, memorable password."),
    form([
      field("New password", { name: "password", type: "password", required: true, minlength: 12, maxlength: 256, autocomplete: "new-password" }),
      field("Repeat password", { name: "repeat", type: "password", required: true, autocomplete: "new-password" }),
    ], "Save password", async ({ password, repeat }) => {
      if (password !== repeat) throw new Error("The passwords do not match.");
      await post("/auth/setup", { token, password });
      toast("Password saved. You can sign in now.");
      go("#/login");
    }, { block: true }));
}

// join lets someone sign up to an organization that takes sign-ups. They
// start as a listener; an administrator can give them more roles.
export async function join(parts) {
  const slug = parts[1] || "";
  let org;
  try {
    org = await get(`/auth/join/${encodeURIComponent(slug)}`);
  } catch (e) {
    return centered(h("h1", {}, "Sign-ups are closed"), h("p", {}, e.message), h("a", { class: "btn", href: "#/login" }, "Sign in"));
  }
  centered(
    h("h1", {}, `Join ${org.name}`),
    h("p", { class: "muted" }, "Make an account to listen to and buy music here."),
    form([
      field("Your name", { name: "name", required: true, maxlength: 200, autocomplete: "name" }),
      field("Email", { name: "email", type: "email", required: true, autocomplete: "username" }),
      field("Password (12+ characters)", { name: "password", type: "password", required: true, minlength: 12, maxlength: 256, autocomplete: "new-password" }),
      field("Repeat password", { name: "repeat", type: "password", required: true, autocomplete: "new-password" }),
    ], "Create account", async (data) => {
      if (data.password !== data.repeat) throw new Error("The passwords do not match.");
      await post(`/auth/join/${encodeURIComponent(slug)}`, { name: data.name, email: data.email, password: data.password });
      try {
        await post("/auth/login", { email: data.email, password: data.password });
      } catch {
        throw new Error("This email already has an account. Sign in with its own password instead.");
      }
      await afterSignIn();
    }, { block: true }),
    h("p", { class: "small" }, h("a", { href: "#/login" }, "I already have an account")));
}

// bootstrap creates the first system administrator of a new server.
export async function bootstrap() {
  const needed = await get("/auth/bootstrap").catch(() => ({}));
  if (!needed.needed) return go("#/login");
  centered(
    h("h1", {}, "Welcome to Odrerir"),
    h("p", {}, "This is a new server. Tell it where people will reach it, then create the system administrator account. A guided setup follows."),
    h("p", { class: "small muted" }, "Until this account exists, anyone who opens this page can create it, so do it now."),
    form([
      field("Base URL of this server", { name: "base_url", type: "url", required: true, value: location.origin, placeholder: "https://music.example.org" }),
      h("p", { class: "small muted" }, "The address people will type, such as https://music.example.org. Links in invitations use it. You can change it later."),
      field("Your name", { name: "name", required: true, autocomplete: "name" }),
      field("Email", { name: "email", type: "email", required: true, autocomplete: "username" }),
      field("Password (12+ characters)", { name: "password", type: "password", required: true, minlength: 12, maxlength: 256, autocomplete: "new-password" }),
    ], "Create account", async (data) => {
      await post("/auth/bootstrap", { base_url: data.base_url, name: data.name, email: data.email, password: data.password });
      await post("/auth/login", { email: data.email, password: data.password });
      await afterSignIn();
    }, { block: true }));
}
