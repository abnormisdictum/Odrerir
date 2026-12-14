// Server settings (web address, certificate, post-quantum switch, backup
// store) and settings backups. The cards are shared by the System pages
// and the guided first-run setup.
import { h, form, field, toast } from "../dom.js";
import { get, put, post } from "../api.js";

// loadServer reads the server settings; save(change) merges a change into
// them and applies it at once on the server.
export async function loadServer() {
  const cur = await get("/system/server");
  cur.save = async (change) => {
    const next = structuredClone(cur.settings);
    for (const [k, v] of Object.entries(change)) next[k] = typeof v === "object" ? { ...next[k], ...v } : v;
    await put("/system/server", next);
    Object.assign(cur, await get("/system/server"));
  };
  return cur;
}

// readFile returns the text of the file chosen in an <input type=file>.
function readFile(input) {
  const f = input.files && input.files[0];
  return f ? f.text() : Promise.resolve("");
}

// radio makes one choice of a group, with more fields shown when chosen.
function radio(name, value, checked, label, help, ...more) {
  const box = more.length ? h("div", { class: "more stack", hidden: !checked }, more) : null;
  const input = h("input", { type: "radio", name, value, checked });
  return { input, box, el: h("label", { class: "check" }, input,
    h("span", {}, h("strong", {}, label), h("br"), h("span", { class: "small muted" }, help), box)) };
}

function choices(list) {
  const wrap = h("div", { class: "choice", role: "radiogroup" }, list.map((c) => c.el));
  wrap.addEventListener("change", () => list.forEach((c) => c.box && (c.box.hidden = !c.input.checked)));
  return wrap;
}

function check(name, label, help, checked) {
  return h("label", { class: "check" }, h("input", { type: "checkbox", name, checked }),
    h("span", {}, h("strong", {}, label), h("br"), h("span", { class: "small muted" }, help)));
}

// addressCard: the web address and where the certificate comes from.
export function addressCard(cur, onSaved, submit = "Save") {
  const s = cur.settings;
  const certFile = h("input", { type: "file", accept: ".pem,.crt,.cer" });
  const keyFile = h("input", { type: "file", accept: ".pem,.key" });
  const modes = [
    radio("mode", "self", s.tls.mode === "self", "Make its own certificate",
      "Works at once. Browsers warn that it is not trusted; fine for trying Odrerir or a private network."),
    radio("mode", "acme", s.tls.mode === "acme", "Free certificate from Let's Encrypt",
      "Needs a domain name that points at this server, and port 443 on the internet forwarded to it.",
      field("Email for expiry notices (optional)", { name: "acme_email", type: "email", value: s.tls.acme_email || "" })),
    radio("mode", "upload", s.tls.mode === "upload", "Upload my own certificate",
      "A certificate and private key from your provider, as PEM files.",
      h("label", { class: "field" }, h("span", {}, "Certificate (full chain)"), certFile),
      h("label", { class: "field" }, h("span", {}, cur.has_tls_key ? "Private key (leave empty to keep the saved one)" : "Private key"), keyFile)),
  ];
  return h("section", { class: "card stack" },
    h("h2", {}, "Web address and certificate"),
    form([
      field("Web address", { name: "public_url", type: "url", required: true, value: s.public_url, placeholder: "https://music.example.org" }),
      h("p", { class: "small muted" }, "The address people type to reach Odrerir. Links in invitations use it."),
      choices(modes),
    ], submit, async (data) => {
      const tls = { mode: data.mode, acme_email: data.acme_email || "" };
      if (data.mode === "upload") {
        tls.cert_pem = (await readFile(certFile)) || s.tls.cert_pem || "";
        tls.key_pem = await readFile(keyFile);
      }
      await cur.save({ public_url: data.public_url, tls });
      toast("Saved. New connections use it now.");
      onSaved && onSaved();
    }));
}

// securityCard: post-quantum only, and 2FA for everyone.
export function securityCard(cur, policy, onSaved, submit = "Save") {
  return h("section", { class: "card stack" },
    h("h2", {}, "Connection security"),
    form([
      check("pq_only", "Post-quantum protection only",
        "Only browsers with post-quantum key exchange can connect (Chrome or Edge 131+, Firefox 132+, Safari 26+). Turn off only if people with older browsers cannot connect.",
        cur.settings.pq_only),
      check("require_mfa", "Require two-factor authentication for everyone",
        "Everyone signing in with a password must also use an authenticator app.", policy.require_mfa),
    ], submit, async (data) => {
      await cur.save({ pq_only: data.pq_only === "on" });
      Object.assign(policy, await put("/system/settings", { ...policy, require_mfa: data.require_mfa === "on" }));
      toast("Saved.");
      onSaved && onSaved();
    }));
}

// backupStoreCard: where backup copies of files go.
export function backupStoreCard(cur, policy, onSaved, submit = "Save") {
  const b = cur.settings.backup;
  const certFile = h("input", { type: "file", accept: ".pem,.crt,.cer" });
  const modes = [
    radio("mode", "none", b.mode === "none", "No backup copies", "Files are kept in the main store only."),
    cur.bundled_backup && radio("mode", "bundled", b.mode === "bundled", "The backup store on this machine",
      "Ready to use. Protects against a damaged main store, but not against losing this machine."),
    radio("mode", "custom", b.mode === "custom", "Another S3 storage server",
      "Another machine or site, for real protection. It must support post-quantum TLS.",
      field("Address", { name: "endpoint", type: "url", value: b.endpoint || "", placeholder: "https://backup.example.org:8333" }),
      field("Access key", { name: "access_key", value: b.access_key || "", autocomplete: "off" }),
      field(cur.has_backup_key ? "Secret key (leave empty to keep the saved one)" : "Secret key", { name: "secret_key", type: "password", autocomplete: "off" }),
      h("label", { class: "field" }, h("span", {}, "Its certificate, if it is self-made (optional)"), certFile)),
  ].filter(Boolean);
  return h("section", { class: "card stack" },
    h("h2", {}, "Backup copies of files"),
    form([
      choices(modes),
      check("replicate_all", "Keep a backup copy of every organization's files",
        "When off, each organization's admins can still choose it for their own files.", policy.replicate_all),
    ], submit, async (data) => {
      const backup = { mode: data.mode };
      if (data.mode === "custom") {
        Object.assign(backup, { endpoint: data.endpoint, access_key: data.access_key, secret_key: data.secret_key,
          cert_pem: (await readFile(certFile)) || b.cert_pem || "" });
      }
      await cur.save({ backup });
      Object.assign(policy, await put("/system/settings", { ...policy, replicate_all: data.replicate_all === "on" }));
      toast("Saved.");
      onSaved && onSaved();
    }));
}

// page is System > Server settings.
export async function page() {
  const [cur, policy] = await Promise.all([loadServer(), get("/system/settings")]);
  return h("div", {},
    h("h1", {}, "Server settings"),
    h("p", { class: "muted" }, "Changes apply at once, without a restart. On the server's own computer, https://localhost:8443 always works, even if the address or certificate below is wrong."),
    addressCard(cur), securityCard(cur, policy), backupStoreCard(cur, policy));
}

// download saves data as a file on the person's computer.
function download(name, blob) {
  const a = h("a", { href: URL.createObjectURL(blob), download: name });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

// backupCards are the export and restore cards; base is /system or /orgs/{id}.
export function backupCards(base) {
  const result = h("div", { class: "small" });
  return [
    h("section", { class: "card stack" },
      h("h2", {}, "Download a backup"),
      h("p", { class: "muted" }, "Saves the settings as a YAML file. Accounts and files are not included."),
      form([
        field("Passphrase to include passwords and keys (optional, 12+ characters)", { name: "passphrase", type: "password", minlength: 12, autocomplete: "new-password" }),
        h("p", { class: "small muted" }, "Without a passphrase, private keys and secrets are left out and must be entered again after a restore. With one, they are encrypted (Argon2id and AES-256-GCM). Keep the passphrase safe: it cannot be recovered."),
      ], "Download", async ({ passphrase }) => {
        const res = await fetch("/api/v1" + base + "/backup/export", {
          method: "POST", credentials: "same-origin", cache: "no-store",
          headers: { "Content-Type": "application/json" }, body: JSON.stringify({ passphrase }),
        });
        if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || "Something went wrong.");
        const name = (res.headers.get("Content-Disposition") || "").match(/filename="([^"]+)"/)?.[1] || "odrerir-settings.yaml";
        download(name, await res.blob());
      })),
    h("section", { class: "card stack" },
      h("h2", {}, "Restore from a backup"),
      h("p", { class: "muted" }, "Applies the settings in a backup file, with the same checks as the settings pages."),
      form([
        h("label", { class: "field" }, h("span", {}, "Backup file"), h("input", { type: "file", name: "file", accept: ".yaml,.yml", required: true })),
        field("Passphrase (if the backup has one)", { name: "passphrase", type: "password", autocomplete: "off" }),
      ], "Restore", async (data, err, f) => {
        const file = await f.querySelector("input[type=file]").files[0].text();
        try {
          const res = await post(base + "/backup/import", { file, passphrase: data.passphrase });
          result.replaceChildren(h("div", {}, h("p", {}, "Restored: ", res.applied.join(", ") || "nothing"),
            res.skipped?.length > 0 && h("p", { class: "muted" }, "Not on this server, so skipped: ", res.skipped.join(", "))));
          toast("Settings restored.");
        } catch (e) {
          if (e.body?.applied?.length) result.replaceChildren(h("p", {}, "Restored before the problem: ", e.body.applied.join(", ")));
          throw e;
        }
      }),
      result),
  ];
}

// backupsPage is System > Backup and restore.
export async function backupsPage() {
  return h("div", {}, h("h1", {}, "Backup and restore"), backupCards("/system"));
}
