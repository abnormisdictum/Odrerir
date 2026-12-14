// Hands open tracks to the service worker (/sw.js), which decrypts them
// chunk by chunk as the <audio> element streams /stream/<track>.
//
// The page's security policy allows Trusted Types only through the
// "odrerir-sw" policy, which accepts exactly the worker's own address.

const SW_URL = "/sw.js";
const open = new Map(); // track id -> track, in case the worker asks again
let ready = null;

function scriptURL() {
  if (!window.trustedTypes) return SW_URL;
  const policy = trustedTypes.createPolicy("odrerir-sw", {
    createScriptURL: (u) => { if (u !== SW_URL) throw new TypeError("Only the Odrerir worker may load."); return u; },
  });
  return policy.createScriptURL(SW_URL);
}

// The worker may be stopped by the browser at any time and lose its keys;
// it then asks the page for the track again.
function answerWorker(e) {
  if (e.data?.type === "need-track" && e.ports[0]) e.ports[0].postMessage(open.get(e.data.id) || null);
}

// start registers the worker once. It resolves to true when this page is
// controlled by it, so /stream/ requests reach it; false where service
// workers are not available (then whole tracks are decrypted instead).
export function start() {
  if (ready) return ready;
  ready = (async () => {
    if (!("serviceWorker" in navigator) || !window.isSecureContext) return false;
    try {
      navigator.serviceWorker.addEventListener("message", answerWorker);
      await navigator.serviceWorker.register(scriptURL(), { scope: "/" });
      await navigator.serviceWorker.ready;
      if (!navigator.serviceWorker.controller) {
        await new Promise((resolve) => {
          navigator.serviceWorker.addEventListener("controllerchange", resolve, { once: true });
          setTimeout(resolve, 3000);
        });
      }
      return Boolean(navigator.serviceWorker.controller);
    } catch {
      return false;
    }
  })();
  return ready;
}

// offer hands a track to the worker and returns the address to play.
export async function offer(t) {
  open.set(t.id, t);
  const worker = navigator.serviceWorker.controller;
  await new Promise((resolve, reject) => {
    const ch = new MessageChannel();
    const timer = setTimeout(() => reject(new Error("The player did not start. Reload the page and try again.")), 3000);
    ch.port1.onmessage = () => { clearTimeout(timer); resolve(); };
    worker.postMessage({ type: "track", track: t }, [ch.port2]);
  });
  return `/stream/${encodeURIComponent(t.id)}`;
}

// forget drops every track key from the page and the worker (sign-out, lock).
export function forget() {
  open.clear();
  navigator.serviceWorker?.controller?.postMessage({ type: "forget" });
}
