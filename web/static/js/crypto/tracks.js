// Tracks a listener bought, and an artist's side of selling them.
//
// The artist's browser opens a track's key K and wraps it to the
// organization's key service (shareWithService). On purchase the service
// wraps K again to the buyer's own public key. The buyer's browser checks
// the artist's signatures on the manifest, opens K with its own private
// key (openTrack) and decrypts each chunk as it streams (see /sw.js).
import { get, put } from "../api.js";
import { b64, unb64, utf8, aesKey, open } from "./util.js";
import { current } from "./keys.js";
import { verifyManifest, openMeta, ownKey, getChunk, chunkNonce, chunkAAD } from "./files.js";
import { sealTo, openSealed } from "./wrap.js";

// The same texts as internal/keyservice.
const serviceAAD = (org, file) => utf8(`odrerir-service-v1|${org}|${file}`);
const listenerAAD = (org, file, listener) => utf8(`odrerir-grant-v1|${org}|${file}|${listener}`);

// shareWithService lets buyers play one of the artist's own tracks: K is
// wrapped to the organization's service key and sent to the server.
export async function shareWithService(f, servicePublicKey) {
  const raw = await ownKey(f);
  try {
    const wrapped = await sealTo(servicePublicKey, raw, serviceAAD(f.org_id, f.id));
    await put(`/me/tracks/${f.id}/service-key`, { service_key: b64(wrapped) });
  } finally {
    raw.fill(0);
  }
}

export const servicePublicKey = async () => unb64((await get("/me/service-key")).kem_public);

// openTrack prepares a bought track for playing: it checks the artist's
// signatures and opens K with the listener's unlocked private key. The
// result holds K as a non-extractable CryptoKey.
export async function openTrack(fileID, listenerID) {
  const keys = current();
  if (!keys) throw new Error("Unlock your encryption key first.");
  const t = await get(`/me/library/${fileID}`);
  const m = verifyManifest(t, { mldsa: unb64(t.owner_mldsa_public), ed: unb64(t.owner_ed25519_public) });
  if (m.chunk_count !== t.chunk_count) throw new Error("This track's manifest does not match it.");
  let raw;
  try {
    raw = await openSealed(unb64(t.wrapped_key), keys.kem.secretKey, listenerAAD(t.org_id, t.file_id, listenerID));
  } catch {
    throw new Error("This track's key does not open with your key.");
  }
  const K = await aesKey(raw);
  raw.fill(0);
  const meta = await openMeta(K, t.file_id, m);
  return {
    id: t.file_id, org: t.org_id, key: K, chunkSize: m.chunk_size, count: m.chunk_count, base: `/api/v1/me/library/${t.file_id}`,
    size: meta.size, type: meta.type || "application/octet-stream",
    title: t.title, artist: t.artist_name, artistID: t.owner_id,
  };
}

// wholeTrack decrypts a whole track into a Blob, for browsers that cannot
// stream it through the service worker. Chunks are fetched a few at a time.
export async function wholeTrack(t) {
  const base = t.base;
  const parts = new Array(t.count);
  let next = 0;
  const worker = async () => {
    while (next < t.count) {
      const i = next++;
      const final = i === t.count - 1;
      parts[i] = await open(t.key, chunkNonce(i, final), await getChunk(base, i), chunkAAD(t.org, t.id, i, final));
    }
  };
  await Promise.all(Array.from({ length: Math.min(16, t.count) }, worker));
  return new Blob(parts, { type: t.type });
}
