// The player bar at the bottom of every page. It lives outside the page
// area, so music keeps playing while the person moves around. It plays a
// queue of tracks (from the listener's library, or the person's own files
// and files they review), streaming and decrypting
// them chunk by chunk through the service worker (or, where there is
// none, decrypting each track in the page first).
//
// To start without a noticeable delay, a track is prepared as soon as the
// pointer reaches its play button: its key is opened and its first chunks
// are fetched and decrypted before the click.
import { h, fill, toast } from "../dom.js";
import * as keys from "../crypto/keys.js";
import { openTrack, wholeTrack } from "../crypto/tracks.js";
import * as stream from "./stream.js";
import { askUnlock } from "./unlock.js";
import { icon } from "../icons.js";
import { cover } from "./parts.js";

const st = { me: null, queue: [], index: -1, track: null, blob: null, seeking: false, loading: 0, blessed: false };
const watchers = new Set();
const opened = new Map(); // item key -> Promise of the opened track (its key), for this page only
let audio, ui;

const canListen = () => Boolean(st.me && (st.me.features || []).includes("listen"));

// mount shows the player for people who may listen (and for anyone while
// something plays), and starts the worker.
export function mount(me) {
  const other = st.me && st.me.user.id !== me.user.id;
  st.me = me;
  if (other) stop();
  if (canListen() || st.queue.length) show();
  else hide();
}

function show() {
  const root = document.getElementById("player");
  if (!ui) build(root);
  root.hidden = false;
  document.body.classList.add("has-player");
  stream.start();
}

function hide() {
  document.body.classList.remove("has-player");
  const root = document.getElementById("player");
  if (root) root.hidden = true;
}

// stop ends playback and forgets every key (on sign-out).
export function stop() {
  st.loading++;
  if (audio) { audio.pause(); audio.removeAttribute("src"); audio.load(); }
  releaseBlob();
  stream.forget();
  opened.clear();
  Object.assign(st, { queue: [], index: -1, track: null });
  hide();
  if (ui) render();
}

// opening opens a track's key once per page. An item with its own open()
// (an own file, a file under review) opens that way; others are bought
// tracks in the library.
function opening(item) {
  const k = (item.open ? "own:" : "") + item.file_id;
  if (!opened.has(k)) {
    const p = item.open ? item.open() : openTrack(item.file_id, st.me.user.id);
    p.catch(() => opened.delete(k));
    opened.set(k, p);
  }
  return opened.get(k);
}

// prepare gets a track ready to play at once: called when the pointer
// reaches a play button, and for the next track in the queue. It takes an
// item like play() does, or a library file id.
export async function prepare(item) {
  if (typeof item === "string") item = { file_id: item };
  if (!item?.file_id || !st.me || (!item.open && !canListen()) || !keys.isUnlocked()) return;
  try {
    const t = await opening(item);
    if (await stream.start()) {
      await stream.offer(t);
      stream.prefetch(t.id);
    }
  } catch { /* it is tried again on play */ }
}

// play plays items (file_id, title, artist_name, and optionally artist_id,
// href for the title's link, and open() for a file that is not a bought
// track) starting at index. Call it straight from a click, so the browser
// lets the player start sound.
export function play(items, index = 0) {
  show();
  bless();
  st.queue = items;
  return load(index);
}

// bless lets the audio element play later, after the key is opened:
// browsers allow sound only in answer to a click, so the first click
// plays a moment of silence right away.
function bless() {
  if (st.blessed || !audio) return;
  audio.src = SILENCE;
  audio.play().then(() => { st.blessed = true; }).catch(() => {});
}

// toggle pauses or resumes; true if something is loaded.
export function toggle() {
  if (!st.track) return false;
  if (audio.paused) audio.play().catch((e) => toast(e.message)); else audio.pause();
  return true;
}

export const nowPlaying = () => ({ fileID: st.queue[st.index]?.file_id || null, playing: Boolean(audio && !audio.paused && st.track) });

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
  const mine = ++st.loading; // a newer click wins over an older one still opening
  const stale = () => mine !== st.loading;
  st.index = i;
  st.track = null;
  render(item, true);
  try {
    if (!keys.isUnlocked() && !(await askUnlock())) { if (!stale()) render(item); return; }
    const t = await opening(item);
    if (stale()) return;
    let src;
    if (await stream.start()) {
      src = await stream.offer(t);
    } else {
      slowNotice();
      src = URL.createObjectURL(await wholeTrack(t));
      if (stale()) { URL.revokeObjectURL(src); return; }
    }
    if (stale()) return;
    releaseBlob();
    if (src.startsWith("blob:")) st.blob = src;
    st.track = t;
    audio.src = src;
    render(item);
    media(item);
    await audio.play();
    st.blessed = true;
    prepare(st.queue[i + 1]);
  } catch (e) {
    if (stale()) return;
    render(item);
    if (e.name === "NotAllowedError") toast("Press play to start.");
    else if (e.name !== "AbortError") toast(e.message);
  }
}

// slowNotice says once why tracks wait to be decrypted whole: without
// the worker there is no streaming. Browsers refuse workers from a server
// whose certificate they do not trust.
function slowNotice() {
  if (st.noticed) return;
  st.noticed = true;
  toast(/certificate/i.test(stream.failure())
    ? "This browser does not trust the server's certificate, so tracks are decrypted whole before they play. With a trusted certificate they start at once."
    : "This browser cannot stream here, so tracks are decrypted whole before they play.");
}

function releaseBlob() {
  if (st.blob) { URL.revokeObjectURL(st.blob); st.blob = null; }
}

// SILENCE is a tenth of a second of silent WAV, made here (no request).
const SILENCE = (() => {
  const n = 800, b = new DataView(new ArrayBuffer(44 + n));
  const w = (o, s) => [...s].forEach((c, i) => b.setUint8(o + i, c.charCodeAt(0)));
  w(0, "RIFF"); b.setUint32(4, 36 + n, true); w(8, "WAVEfmt "); b.setUint32(16, 16, true);
  b.setUint16(20, 1, true); b.setUint16(22, 1, true); b.setUint32(24, 8000, true); b.setUint32(28, 8000, true);
  b.setUint16(32, 1, true); b.setUint16(34, 8, true); w(36, "data"); b.setUint32(40, n, true);
  for (let i = 0; i < n; i++) b.setUint8(44 + i, 128);
  return URL.createObjectURL(new Blob([b.buffer], { type: "audio/wav" }));
})();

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
    play: btn("play_arrow", "Play", () => { if (!toggle() && st.queue.length) play(st.queue, Math.max(st.index, 0)); }, "play-btn"),
    next: btn("skip_next", "Next", next),
    pos: h("span", { class: "time" }, "0:00"),
    dur: h("span", { class: "time" }, "0:00"),
    seek: h("input", { type: "range", min: 0, max: 1000, value: 0, step: 1, "aria-label": "Position", class: "seek" }),
    vol: h("input", { type: "range", min: 0, max: 1, step: 0.01, "aria-label": "Volume", class: "volume" }),
    mute: btn("volume_up", "Mute", () => { audio.muted = !audio.muted; }),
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
    if (st.track && Number.isFinite(audio.duration)) audio.currentTime = (ui.seek.value / 1000) * audio.duration;
    st.seeking = false;
  });
  ui.seek.addEventListener("blur", () => { st.seeking = false; }); // a drag that never ended
  for (const ev of ["timeupdate", "durationchange", "loadedmetadata", "seeked"]) audio.addEventListener(ev, progress);
  audio.addEventListener("play", () => { setPlayIcon(); notify(); });
  audio.addEventListener("pause", () => { setPlayIcon(); notify(); });
  audio.addEventListener("waiting", () => ui.play.classList.add("busy"));
  audio.addEventListener("playing", () => ui.play.classList.remove("busy"));
  audio.addEventListener("volumechange", showVolume);
  audio.addEventListener("ended", () => { if (st.track) next(); }); // not the moment of silence
  audio.addEventListener("error", () => { if (st.track) toast("This track could not be played."); });
  if ("mediaSession" in navigator) {
    const ms = navigator.mediaSession;
    const set = (a, fn) => { try { ms.setActionHandler(a, fn); } catch { /* not offered here */ } };
    set("play", () => toggle());
    set("pause", () => audio.pause());
    set("nexttrack", next);
    set("previoustrack", prev);
    set("seekto", (d) => { if (st.track && Number.isFinite(d.seekTime)) audio.currentTime = d.seekTime; });
  }
  fill(root, h("div", { class: "player", role: "region", "aria-label": "Player" },
    h("div", { class: "np" }, ui.cover, h("div", { class: "np-text" }, ui.title, ui.artist)),
    h("div", { class: "transport" },
      h("div", { class: "buttons" }, ui.prev, ui.play, ui.next),
      h("div", { class: "seekbar" }, ui.pos, ui.seek, ui.dur)),
    h("div", { class: "vol" }, ui.mute, ui.vol),
    audio));
  // Some devices (iPhone, iPad) keep the volume with their own buttons and
  // ignore a page's volume; the slider is hidden there.
  if (!volumeWorks()) ui.vol.hidden = true;
  showVolume();
  render();
}

function volumeWorks() {
  const was = audio.volume, probe = was === 0.5 ? 0.4 : 0.5;
  audio.volume = probe;
  const ok = Math.abs(audio.volume - probe) < 0.01;
  audio.volume = was;
  return ok;
}

function showVolume() {
  const off = audio.muted || audio.volume === 0;
  fill(ui.mute, icon(off ? "volume_off" : "volume_up", 24, true));
  ui.mute.setAttribute("aria-label", audio.muted ? "Unmute" : "Mute");
  ui.mute.title = audio.muted ? "Unmute" : "Mute";
  if (document.activeElement !== ui.vol) ui.vol.value = audio.volume;
}

function setPlayIcon() {
  const playing = !audio.paused;
  fill(ui.play, icon(playing ? "pause" : "play_arrow", 24, true));
  ui.play.setAttribute("aria-label", playing ? "Pause" : "Play");
  ui.play.title = playing ? "Pause" : "Play";
}

function progress() {
  ui.seek.disabled = !st.track;
  if (!st.track) { ui.pos.textContent = ui.dur.textContent = "0:00"; ui.seek.value = 0; return; }
  if (st.seeking) return;
  const d = audio.duration;
  ui.pos.textContent = time(audio.currentTime);
  ui.dur.textContent = time(d);
  ui.seek.value = Number.isFinite(d) && d > 0 ? Math.round((audio.currentTime / d) * 1000) : 0;
}

function render(item = st.queue[st.index], loading = false) {
  fill(ui.cover, item ? cover(item.file_id, "small") : null);
  ui.title.textContent = item ? item.title : "Nothing playing";
  ui.title.setAttribute("href", item?.href || "#/library");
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
