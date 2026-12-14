// Hands open tracks to the service worker (/sw.js), which decrypts them
// chunk by chunk as the <audio> element streams /stream/<track>.
//
// The page's security policy allows Trusted Types only through the
// "odrerir-sw" policy, which accepts exactly the worker's own address.

const SW_URL = "/sw.js";
const open = new Map(); // track id -> track, in case the worker asks again
let ready = null;
let policy = null;
let why = ""; // why the worker could not start, if it could not

// failure is the browser's reason the worker could not start ("" if none).
export const failure = () => why;

function scriptURL() {
  if (!window.trustedTypes) return SW_URL;
  policy ||= trustedTypes.createPolicy("odrerir-sw", {
    createScriptURL: (u) => { if (u !== SW_URL) throw new TypeError("Only the Odrerir worker may load."); return u; },
  });
  return policy.createScriptURL(SW_URL);
}

// within resolves to the promise's value, or to fallback after ms.
const within = (p, ms, fallback) => Promise.race([p, new Promise((r) => setTimeout(() => r(fallback), ms))]);

// The worker may be stopped by the browser at any time and lose its keys;
// it then asks the page for the track again.
function answerWorker(e) {
  if (e.data?.type === "need-track" && e.ports[0]) e.ports[0].postMessage(open.get(e.data.id) || null);
}

// controlled waits until the worker controls this page. A page loaded
// with a forced reload is not controlled even though the worker runs, so
// the worker is asked to take it over.
async function controlled(reg) {
  if (navigator.serviceWorker.controller) return true;
  const changed = new Promise((r) => navigator.serviceWorker.addEventListener("controllerchange", () => r(true), { once: true }));
  (reg.active || reg.waiting || reg.installing)?.postMessage({ type: "claim" });
  return within(changed, 4000, Boolean(navigator.serviceWorker.controller));
}

// start registers the worker once. It resolves to true when this page is
// controlled by it, so /stream/ requests reach it; false where service
// workers are not available (then tracks are decrypted in the page).
// It never waits more than a few seconds.
export function start() {
  if (ready) return ready;
  ready = (async () => {
    if (!("serviceWorker" in navigator) || !window.isSecureContext) return false;
    try {
      navigator.serviceWorker.addEventListener("message", answerWorker);
      const reg = await within(navigator.serviceWorker.register(scriptURL(), { scope: "/" }), 5000, null);
      if (!reg) { why = "The worker took too long to start."; return false; }
      await within(navigator.serviceWorker.ready, 5000, null);
      return await controlled(reg);
    } catch (e) {
      why = String(e?.message || e);
      return false;
    }
  })();
  ready.then((ok) => { if (!ok) ready = null; }); // try again at the next track
  return ready;
}

// offer hands a track to the worker and returns the address to play.
export async function offer(t) {
  open.set(t.id, t);
  const worker = navigator.serviceWorker.controller;
  if (!worker) throw new Error("The player is not ready.");
  await new Promise((resolve, reject) => {
    const ch = new MessageChannel();
    const timer = setTimeout(() => reject(new Error("The player did not answer.")), 3000);
    ch.port1.onmessage = () => { clearTimeout(timer); resolve(); };
    worker.postMessage({ type: "track", track: t }, [ch.port2]);
  });
  return `/stream/${encodeURIComponent(t.id)}`;
}

// prefetch asks the worker to fetch and decrypt a track's first chunks,
// so it starts the moment it is played.
export function prefetch(id) {
  navigator.serviceWorker?.controller?.postMessage({ type: "prefetch", id });
}

// forget drops every track key from the page and the worker (sign-out).
export function forget() {
  open.clear();
  navigator.serviceWorker?.controller?.postMessage({ type: "forget" });
}
