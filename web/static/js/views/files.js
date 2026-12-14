// "My files": the person's encrypted folder. Files of any format and size
// are encrypted in this browser before they are uploaded; the server only
// ever holds ciphertext.
import { h, form, field, toast, date } from "../dom.js";
import * as keys from "../crypto/keys.js";
import * as files from "../crypto/files.js";

export async function page() {
  const body = h("div", { class: "stack" });
  const render = async () => body.replaceChildren(...(await content(render)));
  await render();
  return [h("h1", {}, "My files"), body];
}

async function content(render) {
  if (!keys.isUnlocked()) {
    const saved = await keys.remote();
    return [saved ? unlockCard(render) : keyCard(render)];
  }
  return [uploadCard(render), await listCard(render)];
}

// keyCard sets up the person's encryption key. It is also a step of the
// first-run setup.
export function keyCard(onDone) {
  return h("section", { class: "card stack" },
    h("h2", {}, "Set up your encryption key"),
    h("p", {}, "Your files are encrypted on this device before they are uploaded. Choose a passphrase to protect your key. You will need it each time you open your files."),
    h("p", { class: "small error" }, "Nobody can recover a lost passphrase, not even an administrator. If you lose it, your files are lost. Write it down somewhere safe."),
    form([
      field("Passphrase (12+ characters)", { name: "pass", type: "password", required: true, minlength: 12, maxlength: 256, autocomplete: "new-password" }),
      field("Passphrase again", { name: "again", type: "password", required: true, minlength: 12, maxlength: 256, autocomplete: "new-password" }),
    ], "Create key", async ({ pass, again }) => {
      if (pass !== again) throw new Error("The two passphrases are not the same.");
      await keys.create(pass);
      toast("Your encryption key is ready.");
      await onDone();
    }));
}

function unlockCard(render) {
  return h("section", { class: "card stack" },
    h("h2", {}, "Unlock your files"),
    h("p", { class: "muted" }, "Enter your encryption passphrase. It stays on this device."),
    form([
      field("Passphrase", { name: "pass", type: "password", required: true, autocomplete: "current-password" }),
    ], "Unlock", async ({ pass }) => {
      await keys.unlock(pass);
      await render();
    }));
}

const progress = () => h("progress", { max: 1, value: 0, hidden: true });

function uploadCard(render) {
  const input = h("input", { type: "file", multiple: true, name: "files" });
  const bar = progress();
  const status = h("p", { class: "small muted", role: "status" });
  return h("section", { class: "card stack" },
    h("div", { class: "row between" }, h("h2", {}, "Upload"),
      h("button", { class: "btn secondary small", type: "button", onclick: () => { keys.lock(); render(); } }, "Lock")),
    h("p", { class: "small muted" }, "Any audio format and any size. Files are split into chunks and encrypted here before they leave this device."),
    form([h("label", { class: "field" }, h("span", {}, "Files"), input), bar, status], "Encrypt and upload", async () => {
      const list = [...input.files];
      if (!list.length) throw new Error("Choose a file first.");
      bar.hidden = false;
      for (const [n, f] of list.entries()) {
        status.textContent = `Encrypting ${f.name} (${n + 1} of ${list.length})…`;
        await files.upload(f, (done, total) => { bar.value = done / total; });
      }
      toast(list.length === 1 ? "Uploaded." : `Uploaded ${list.length} files.`);
      await render();
    }));
}

function size(n) {
  const u = ["bytes", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${i ? n.toFixed(1) : n} ${u[i]}`;
}

async function listCard(render) {
  const list = await files.list();
  const player = h("div", { class: "stack" });
  const rows = list.map((f) => fileRow(f, player, render));
  return h("section", { class: "card stack" },
    h("h2", {}, "Your files"),
    player,
    list.length
      ? h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, "Name"), h("th", {}, "Size"), h("th", {}, "Added"), h("th", {}, ""))), h("tbody", {}, rows))
      : h("p", { class: "muted" }, "No files yet."));
}

function fileRow(f, player, render) {
  const bar = progress();
  const busy = async (btn, fn) => {
    btn.disabled = true;
    bar.hidden = false;
    try { await fn(); } catch (e) { toast(e.message); } finally { btn.disabled = false; bar.hidden = true; }
  };
  const fetchBlob = () => files.download(f, (d, t) => { bar.value = d / t; });
  const play = h("button", { class: "btn secondary small", type: "button", onclick: (e) => busy(e.currentTarget, async () => {
    const url = URL.createObjectURL(await fetchBlob());
    const audio = h("audio", { controls: true, src: url, autoplay: true });
    audio.addEventListener("emptied", () => URL.revokeObjectURL(url), { once: true });
    player.replaceChildren(h("p", { class: "small" }, "Playing ", h("strong", {}, f.name)), audio);
  }) }, "Play");
  const save = h("button", { class: "btn secondary small", type: "button", onclick: (e) => busy(e.currentTarget, async () => {
    const url = URL.createObjectURL(await fetchBlob());
    const a = h("a", { href: url, download: f.name });
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 60_000);
  }) }, "Download");
  const remove = h("button", { class: "btn secondary small", type: "button", onclick: (e) => busy(e.currentTarget, async () => {
    if (!confirm(`Delete ${f.name}? This cannot be undone.`)) return;
    await files.remove(f.id);
    toast("Deleted.");
    await render();
  }) }, "Delete");
  return h("tr", {},
    h("td", {}, f.name, f.problem && h("p", { class: "small error" }, f.problem), bar),
    h("td", {}, f.problem ? "" : size(f.size)),
    h("td", {}, date(f.finished_at)),
    h("td", { class: "actions" }, !f.problem && [play, save], remove));
}
