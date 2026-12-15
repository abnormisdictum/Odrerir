// "My files": the person's encrypted folder. Files of any format and size
// are encrypted in this browser before they are uploaded; the server only
// ever holds ciphertext.
import { h, form, field, toast, date } from "../dom.js";
import * as keys from "../crypto/keys.js";
import * as files from "../crypto/files.js";
import { get } from "../api.js";
import { timeline, statusBadge } from "./runs.js";
import * as player from "../listen/player.js";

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
  return [uploadCard(render, await files.rules()), await listCard(render)];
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

export function unlockCard(render) {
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

function uploadCard(render, rules) {
  const head = h("div", { class: "row between" }, h("h2", {}, "Upload"),
    h("button", { class: "btn secondary small", type: "button", onclick: () => { keys.lock(); render(); } }, "Lock"));
  if (!rules.can_upload) {
    return h("section", { class: "card stack" }, head,
      h("p", { class: "muted" }, "You don't have permission to upload in this organization. Ask one of its admins if you should."));
  }
  const formats = rules.formats?.length ? rules.formats : null;
  const input = h("input", { type: "file", multiple: true, name: "files", accept: formats ? formats.map((f) => "." + f).join(",") : null });
  const bar = progress();
  const status = h("p", { class: "small muted", role: "status" });
  return h("section", { class: "card stack" }, head,
    h("p", { class: "small muted" }, formats ? `Accepted formats: ${formats.join(", ")}.` : "Any audio format.",
      ` Up to ${size(rules.max_bytes)} each. Files are split into chunks and encrypted here before they leave this device.`),
    form([h("label", { class: "field" }, h("span", {}, "Files"), input), bar, status], "Encrypt and upload", async () => {
      const list = [...input.files];
      if (!list.length) throw new Error("Choose a file first.");
      list.forEach((f) => files.checkFile(f, rules));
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
  // Every file that opened plays in the player bar, one after another,
  // streamed and decrypted chunk by chunk.
  const playable = list.filter((f) => !f.problem);
  const items = playable.map((f) => ({ file_id: f.id, title: f.name, artist_name: "My files", href: "#/files", open: () => files.openForPlay(f) }));
  const rows = list.map((f) => fileRow(f, items, playable.indexOf(f), render));
  return h("section", { class: "card stack" },
    h("h2", {}, "Your files"),
    list.length
      ? h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, "Name"), h("th", {}, "Size"), h("th", {}, "Status"), h("th", {}, "Added"), h("th", {}, ""))), h("tbody", {}, rows))
      : h("p", { class: "muted" }, "No files yet."));
}

function fileRow(f, items, index, render) {
  const bar = progress();
  const busy = async (btn, fn) => {
    btn.disabled = true;
    bar.hidden = false;
    try { await fn(); } catch (e) { toast(e.message); } finally { btn.disabled = false; bar.hidden = true; }
  };
  const fetchBlob = () => files.download(f, (d, t) => { bar.value = d / t; });
  const warm = () => index >= 0 && player.prepare(items[index]);
  const play = h("button", { class: "btn secondary small", type: "button", onpointerenter: warm, onfocus: warm,
    onclick: () => player.play(items, index) }, "Play");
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
    h("td", {}, statusCell(f)),
    h("td", {}, date(f.finished_at)),
    h("td", { class: "actions" }, !f.problem && [play, save], remove));
}

// statusCell shows where a file is in the workflow, and on request the
// history of its workflow runs, step by step.
function statusCell(f) {
  const label = f.outcome === "published" ? h("span", { class: "badge ok" }, "Published")
    : f.outcome === "returned" ? h("span", { class: "badge off" }, "Returned")
    : h("span", { class: "badge" }, `Waiting: ${f.stage_name || "review"}`);
  const more = h("button", { class: "linkish small", type: "button", onclick: async (e) => {
    const row = e.currentTarget.closest("tr");
    if (row.nextElementSibling?.classList.contains("history-row")) { row.nextElementSibling.remove(); return; }
    const { runs } = await get(`/me/files/${f.id}/runs`);
    row.after(h("tr", { class: "history-row" }, h("td", { colspan: 5 }, h("div", { class: "stack" },
      runs.map((r) => h("div", { class: "stack" },
        h("p", { class: "small" }, h("strong", {}, `Attempt ${r.attempt}`), " ", statusBadge(r.status)), timeline(r)))))));
  } }, "History");
  return [label, " ", more];
}
