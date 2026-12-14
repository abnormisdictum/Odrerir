// The player bar at the bottom of every page. It lives outside the page
// area, so music keeps playing while the person moves around. It plays a
// queue of tracks from the listener's library, streaming and decrypting
// them through the service worker (or, where there is none, decrypting
// each whole track first).
import { h, fill, toast } from "../dom.js";
import * as keys from "../crypto/keys.js";
import { openTrack, wholeTrack } from "../crypto/tracks.js";
import * as stream from "./stream.js";
import { askUnlock } from "./unlock.js";
import { icon } from "../icons.js";
import { cover } from "./parts.js";

const st = { me: null, queue: [], index: -1, track: null, blob: null, seeking: false };
const watchers = new Set();
let audio, ui;

// mount shows the player for people who may listen, and starts the worker.
export function mount(me) {
  st.me = me;
  const root = document.getElementById("player");
  if (!(me.features || []).includes("listen")) { stop(); root.hidden = true; return; }
  root.hidden = false;
  document.body.classList.add("has-player");
  if (!ui) build(root);
  stream.start();
}

// stop ends playback and forgets every key (on sign-out).
export function stop() {
  if (audio) { audio.pause(); audio.removeAttribute("src"); audio.load(); }
  releaseBlob();
  stream.forget();
  Object.assign(st, { queue: [], index: -1, track: null });
  document.body.classList.remove("has-player");
  const root = document.getElementById("player");
  if (root) root.hidden = true;
  if (ui) render();
}

// play plays items (library entries: file_id, title, artist_name, artist_id)
// starting at index.
export async function play(items, index = 0) {
  st.queue = items;
  await load(index);
}

// toggle pauses or resumes; true if something is loaded.
export function toggle() {
  if (!st.track) return false;
  if (audio.paused) audio.play().catch(() => {}); else audio.pause();
  return true;
}

export const nowPlaying = () => ({ fileID: st.queue[st.index]?.file_id || null, playing: Boolean(audio && !audio.paused) });

// watch calls fn whenever the track or play state changes, while el is in
// the page.
export function watch(el, fn) {
  const w = () => { if (!el.isConnected) watchers.delete(w); else fn(nowPlaying()); };
  watchers.add(w);
  fn(nowPlaying());
}

const notify = () => watchers.forEach((w) => w());

async function load(i) {
  const item = st.queue[i];
  if (!item) return;
  st.index = i;
  st.track = null;
  render(item, true);
  try {
    if (!keys.isUnlocked() && !(await askUnlock())) { render(item); return; }
    const t = await openTrack(item.file_id, st.me.user.id);
    releaseBlob();
    if (await stream.start()) {
      audio.src = await stream.offer(t);
    } else {
      st.blob = URL.createObjectURL(await wholeTrack(t));
      audio.src = st.blob;
    }
    st.track = t;
    render(item);
    media(item);
    await audio.play();
  } catch (e) {
    render(item);
    if (e.name !== "AbortError") toast(e.message);
  }
}

function releaseBlob() {
  if (st.blob) { URL.revokeObjectURL(st.blob); st.blob = null; }
}

const next = () => { if (st.index + 1 < st.queue.length) load(st.index + 1); };
const prev = () => {
  if (audio.currentTime > 3 || st.index === 0) { audio.currentTime = 0; return; }
  load(st.index - 1);
};

// The operating system's media keys and lock screen.
function media(item) {
  if (!("mediaSession" in navigator)) return;
  navigator.mediaSession.metadata = new MediaMetadata({ title: item.title, artist: item.artist_name, album: "Odrerir" });
}

function time(s) {
  if (!Number.isFinite(s)) return "0:00";
  const m = Math.floor(s / 60);
  return `${m}:${String(Math.floor(s % 60)).padStart(2, "0")}`;
}

function build(root) {
  audio = h("audio", { preload: "auto" });
  const btn = (name, label, onclick, cls = "") => h("button", { class: `icon-btn ${cls}`, type: "button", "aria-label": label, title: label, onclick }, icon(name, 24, true));
  ui = {
    cover: h("div", { class: "np-cover" }),
    title: h("a", { class: "np-title", href: "#/library" }),
    artist: h("a", { class: "np-artist" }),
    prev: btn("skip_previous", "Previous", prev),
    play: btn("play_arrow", "Play", () => { if (!toggle() && st.queue.length) load(Math.max(st.index, 0)); }, "play-btn"),
    next: btn("skip_next", "Next", next),
    pos: h("span", { class: "time" }, "0:00"),
    dur: h("span", { class: "time" }, "0:00"),
    seek: h("input", { type: "range", min: 0, max: 1000, value: 0, step: 1, "aria-label": "Position", class: "seek" }),
    vol: h("input", { type: "range", min: 0, max: 1, step: 0.01, "aria-label": "Volume", class: "volume" }),
    mute: btn("volume_up", "Mute", () => { audio.muted = !audio.muted; fill(ui.mute, icon(audio.muted ? "volume_off" : "volume_up", 24, true)); }),
  };
  let v = 0.8;
  try { v = Number(localStorage.getItem("odrerir.volume") ?? 0.8); } catch { /* storage blocked */ }
  audio.volume = ui.vol.value = Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : 0.8;
  ui.vol.addEventListener("input", () => {
    audio.volume = Number(ui.vol.value);
    try { localStorage.setItem("odrerir.volume", ui.vol.value); } catch { /* storage blocked */ }
  });
  ui.seek.addEventListener("input", () => { st.seeking = true; ui.pos.textContent = time((ui.seek.value / 1000) * audio.duration); });
  ui.seek.addEventListener("change", () => {
    if (Number.isFinite(audio.duration)) audio.currentTime = (ui.seek.value / 1000) * audio.duration;
    st.seeking = false;
  });
  audio.addEventListener("timeupdate", progress);
  audio.addEventListener("durationchange", progress);
  audio.addEventListener("play", () => { setPlayIcon(); notify(); });
  audio.addEventListener("pause", () => { setPlayIcon(); notify(); });
  audio.addEventListener("ended", next);
  audio.addEventListener("error", () => { if (st.track) toast("This track could not be played."); });
  if ("mediaSession" in navigator) {
    const ms = navigator.mediaSession;
    ms.setActionHandler("play", () => audio.play());
    ms.setActionHandler("pause", () => audio.pause());
    ms.setActionHandler("nexttrack", next);
    ms.setActionHandler("previoustrack", prev);
  }
  fill(root, h("div", { class: "player", role: "region", "aria-label": "Player" },
    h("div", { class: "np" }, ui.cover, h("div", { class: "np-text" }, ui.title, ui.artist)),
    h("div", { class: "transport" },
      h("div", { class: "buttons" }, ui.prev, ui.play, ui.next),
      h("div", { class: "seekbar" }, ui.pos, ui.seek, ui.dur)),
    h("div", { class: "vol" }, ui.mute, ui.vol),
    audio));
  render();
}

function setPlayIcon() {
  const playing = !audio.paused;
  fill(ui.play, icon(playing ? "pause" : "play_arrow", 24, true));
  ui.play.setAttribute("aria-label", playing ? "Pause" : "Play");
  ui.play.title = playing ? "Pause" : "Play";
}

function progress() {
  if (st.seeking) return;
  const d = audio.duration;
  ui.pos.textContent = time(audio.currentTime);
  ui.dur.textContent = time(d);
  ui.seek.value = Number.isFinite(d) && d > 0 ? Math.round((audio.currentTime / d) * 1000) : 0;
}

function render(item = st.queue[st.index], loading = false) {
  fill(ui.cover, item ? cover(item.file_id, "small") : null);
  ui.title.textContent = item ? item.title : "Nothing playing";
  ui.artist.textContent = item ? (loading ? "Opening…" : item.artist_name) : "Choose a track in your library";
  if (item?.artist_id) ui.artist.setAttribute("href", `#/people/${item.artist_id}`); else ui.artist.removeAttribute("href");
  ui.prev.disabled = !item;
  ui.play.disabled = !item;
  ui.next.disabled = !item || st.index + 1 >= st.queue.length;
  ui.seek.disabled = !st.track;
  setPlayIcon();
  progress();
  notify();
}
