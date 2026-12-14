// Odrerir's service worker: it plays encrypted music while it streams:
// bought tracks, the person's own files and files shared for review.
//
// The player sets an <audio> element's source to /stream/<track>. The
// browser asks for byte ranges of it as it plays and seeks; this worker
// answers each range by fetching only the encrypted chunks that hold
// those bytes, decrypting them with the track key the page handed over,
// and passing the audio on. No whole track is ever downloaded or held in
// memory, and any audio format the browser plays works, with seeking.
//
// The track key arrives as a non-extractable CryptoKey and lives only in
// this worker's memory. If the browser stops the worker, the key is gone,
// and the worker asks the page for it again.
//
// The chunk nonce and associated data must match js/crypto/files.js.
"use strict";

const AHEAD = 6; // chunks fetched ahead of the one being played
const RETRIES = 3;
const CACHE = 48; // decrypted chunks kept per worker, so re-reads and seeks back are instant
const PREFETCH = 8; // chunks decrypted before a track is played, so it starts at once
const tracks = new Map(); // track id -> { id, org, key, chunkSize, count, size, type, base }
// Where chunks may come from: a bought track, an own file, a review.
const BASE = /^\/api\/v1\/(me\/library|me\/files|reviews)\/[0-9a-f-]{36}$/;
const usable = (t) => t && typeof t.base === "string" && BASE.test(t.base);
const chunks = new Map(); // "track/index" -> Promise<Uint8Array>, oldest first

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));

self.addEventListener("message", (e) => {
  const d = e.data || {};
  if (d.type === "track" && usable(d.track)) {
    tracks.set(d.track.id, d.track);
    if (e.ports[0]) e.ports[0].postMessage("ok");
  } else if (d.type === "forget") {
    if (d.id) tracks.delete(d.id); else tracks.clear();
    chunks.clear();
  } else if (d.type === "prefetch") {
    const t = tracks.get(d.id);
    if (t) for (let i = 0; i < Math.min(PREFETCH, t.count); i++) chunk(t, i).catch(() => {});
  } else if (d.type === "claim") {
    self.clients.claim(); // a page opened with a forced reload asks to be served
  }
});

self.addEventListener("fetch", (e) => {
  const url = new URL(e.request.url);
  if (url.origin !== self.location.origin || !url.pathname.startsWith("/stream/")) return;
  e.respondWith(answer(e, decodeURIComponent(url.pathname.slice("/stream/".length))));
});

function chunkNonce(idx, final) {
  const n = new Uint8Array(12);
  new DataView(n.buffer).setBigUint64(0, BigInt(idx));
  n[8] = 0; // variant (A/B watermarks are not built yet)
  n[9] = final ? 1 : 0;
  return n;
}

const chunkAAD = (org, file, idx, final) =>
  new TextEncoder().encode(`odrerir-chunk-v1|${org}|${file}|${idx}|0|${final ? 1 : 0}`);

// trackFor finds a track's key, asking the page if this worker lost it.
async function trackFor(e, id) {
  if (tracks.has(id)) return tracks.get(id);
  const clients = e.clientId ? [await self.clients.get(e.clientId)] : await self.clients.matchAll({ type: "window" });
  for (const client of clients.filter(Boolean)) {
    const t = await ask(client, id);
    if (usable(t)) { tracks.set(id, t); return t; }
  }
  return null;
}

function ask(client, id) {
  return new Promise((resolve) => {
    const ch = new MessageChannel();
    const timer = setTimeout(() => resolve(null), 3000);
    ch.port1.onmessage = (m) => { clearTimeout(timer); resolve(m.data || null); };
    client.postMessage({ type: "need-track", id }, [ch.port2]);
  });
}

// range reads "bytes=start-end" (end optional); null means the whole track.
function range(header, size) {
  const m = /^bytes=(\d+)-(\d*)$/.exec(header || "");
  if (!m) return null;
  const start = Number(m[1]);
  const end = m[2] === "" ? size - 1 : Math.min(Number(m[2]), size - 1);
  return { start, end };
}

async function answer(e, id) {
  const t = await trackFor(e, id);
  if (!t) return new Response("This track is not open.", { status: 404 });
  const headers = { "Content-Type": t.type, "Accept-Ranges": "bytes", "Cache-Control": "no-store" };
  const r = range(e.request.headers.get("Range"), t.size);
  if (t.size === 0) return new Response(new Uint8Array(0), { status: 200, headers: { ...headers, "Content-Length": "0" } });
  if (r && (r.start > r.end || r.start >= t.size)) {
    return new Response(null, { status: 416, headers: { "Content-Range": `bytes */${t.size}` } });
  }
  const { start, end } = r || { start: 0, end: t.size - 1 };
  headers["Content-Length"] = String(end - start + 1);
  if (r) headers["Content-Range"] = `bytes ${start}-${end}/${t.size}`;
  return new Response(body(t, start, end), { status: r ? 206 : 200, headers });
}

// body streams the bytes start..end, decrypting chunk by chunk, a few
// chunks ahead, and only as fast as the player reads.
function body(t, start, end) {
  const first = Math.floor(start / t.chunkSize);
  const last = Math.floor(end / t.chunkSize);
  let next = first;
  const ahead = []; // promises for chunks next, next+1, ...
  const fill = () => {
    while (ahead.length < AHEAD && next + ahead.length <= last) {
      const p = chunk(t, next + ahead.length);
      p.catch(() => {}); // a chunk fetched ahead may never be read
      ahead.push(p);
    }
  };
  return new ReadableStream({
    async pull(ctrl) {
      fill();
      const i = next++;
      const plain = await ahead.shift();
      const from = i === first ? start - i * t.chunkSize : 0;
      const to = i === last ? end - i * t.chunkSize + 1 : plain.length;
      ctrl.enqueue(plain.subarray(from, to));
      if (i === last) ctrl.close();
    },
    cancel() { ahead.length = 0; },
  }, { highWaterMark: 1 });
}

// chunk returns one decrypted chunk, from the small cache or the server.
// Browsers often read the same bytes more than once (to find the length,
// then to play), so each chunk is fetched and decrypted only once.
function chunk(t, i) {
  const k = t.id + "/" + i;
  let p = chunks.get(k);
  if (p) {
    chunks.delete(k); // most recently used goes last
  } else {
    p = fetchChunkPlain(t, i);
    p.catch(() => chunks.delete(k));
  }
  chunks.set(k, p);
  while (chunks.size > CACHE) chunks.delete(chunks.keys().next().value);
  return p;
}

// fetchChunkPlain fetches and decrypts one chunk. A changed, swapped or
// missing chunk fails to decrypt, and the stream stops with an error.
async function fetchChunkPlain(t, i) {
  const final = i === t.count - 1;
  const data = await fetchChunk(`${t.base}/chunks/${i}`);
  return new Uint8Array(await crypto.subtle.decrypt(
    { name: "AES-GCM", iv: chunkNonce(i, final), additionalData: chunkAAD(t.org, t.id, i, final) }, t.key, data));
}

async function fetchChunk(url) {
  for (let attempt = 1; ; attempt++) {
    const res = await fetch(url, { credentials: "same-origin", cache: "no-store" });
    if (res.ok) return res.arrayBuffer();
    if (attempt >= RETRIES || (res.status < 500 && res.status !== 429)) throw new Error("chunk " + res.status);
    await new Promise((r) => setTimeout(r, 500 * attempt));
  }
}
