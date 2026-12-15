// Encrypted files. The browser splits a file of any size or format into
// chunks (64 KB to 1 MB, as the organization's workflow says), encrypts
// each one with a fresh file key K (AES-256-GCM) and uploads them to the
// person's folder. K is wrapped to the person's own public key (X-Wing:
// ML-KEM-768 + X25519) and to the workflow's reviewers, and a manifest that
// names every chunk and every reviewer is signed with ML-DSA-65 and
// Ed25519. The server stores only ciphertext and never sees K, the name or
// the type of the file.
import { ml_kem768_x25519 } from "../../vendor/noble/post-quantum/hybrid.js";
import { ml_dsa65 } from "../../vendor/noble/post-quantum/ml-dsa.js";
import { ed25519 } from "../../vendor/noble/curves/ed25519.js";
import { get, post, del } from "../api.js";
import { b64, unb64, utf8, aesKey, seal, open, sha256, concat } from "./util.js";
import { current } from "./keys.js";
import { state } from "../app.js";

const PARALLEL = 4;
const RETRIES = 3;
const SIG_CONTEXT = utf8("odrerir-manifest-v1");
const META_NONCE = new Uint8Array(12).fill(0xff);
const ZERO_NONCE = new Uint8Array(12);

// chunkNonce is index (8 bytes) | variant (1) | final (1) | 0 0, so no two
// chunks of a file share a nonce and a cut-off file cannot pass as whole.
export function chunkNonce(idx, final, variant = 0) {
  const n = new Uint8Array(12);
  new DataView(n.buffer).setBigUint64(0, BigInt(idx));
  n[8] = variant;
  n[9] = final ? 1 : 0;
  return n;
}

export const chunkAAD = (org, file, idx, final, variant = 0) =>
  utf8(`odrerir-chunk-v1|${org}|${file}|${idx}|${variant}|${final ? 1 : 0}`);

export const chunkCount = (size, chunk) => Math.max(1, Math.ceil(size / chunk));

function unlockedKeys() {
  const k = current();
  if (!k) throw new Error("Unlock your encryption key first.");
  return k;
}

// wrapKey seals K to a public key. Only the matching private key can open it.
async function wrapKey(K, publicKey, fileID) {
  const { cipherText, sharedSecret } = ml_kem768_x25519.encapsulate(publicKey);
  const wrapped = await seal(await aesKey(sharedSecret), ZERO_NONCE, K, utf8(`odrerir-wrap-v1|${fileID}`));
  return { kem_ct: b64(cipherText), wrapped: b64(wrapped) };
}

async function unwrapKey(ownerKey, secretKey, fileID) {
  const shared = ml_kem768_x25519.decapsulate(unb64(ownerKey.kem_ct), secretKey);
  return open(await aesKey(shared), ZERO_NONCE, unb64(ownerKey.wrapped), utf8(`odrerir-wrap-v1|${fileID}`));
}

// readChunk reads one plaintext chunk from disk, so memory use stays small
// whatever the file's size.
async function readChunk(file, idx, chunk) {
  return new Uint8Array(await file.slice(idx * chunk, (idx + 1) * chunk).arrayBuffer());
}

async function putChunk(fileID, idx, body) {
  for (let attempt = 1; ; attempt++) {
    const res = await fetch(`/api/v1/me/files/${fileID}/chunks/${idx}`, {
      method: "PUT", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/octet-stream" }, body,
    });
    if (res.ok) return;
    if (attempt >= RETRIES || (res.status < 500 && res.status !== 429)) {
      let msg = "Uploading a chunk failed.";
      try { msg = (await res.json()).error || msg; } catch { /* no body */ }
      throw new Error(msg);
    }
    await new Promise((r) => setTimeout(r, 500 * attempt));
  }
}

// inParallel runs task(i) for i in 0..n-1, a few at a time.
async function inParallel(n, task) {
  let next = 0;
  const worker = async () => { while (next < n) await task(next++); };
  await Promise.all(Array.from({ length: Math.min(PARALLEL, n) }, worker));
}

// rules returns what the organization's workflow allows to upload.
export const rules = () => get("/me/upload-rules");

const extension = (name) => (name.match(/\.([a-z0-9]+)$/i)?.[1] || "").toLowerCase();

// checkFile refuses a file the workflow does not allow, before any work.
export function checkFile(file, r) {
  if (r.formats?.length && !r.formats.includes(extension(file.name))) {
    throw new Error(`${file.name}: your organization accepts ${r.formats.join(", ")} files.`);
  }
  if (file.size > r.max_bytes) {
    throw new Error(`${file.name} is larger than your organization allows.`);
  }
}

// upload encrypts a file and stores it in the person's folder.
// onProgress(done, total) is called after each chunk.
export async function upload(file, onProgress = () => {}) {
  const keys = unlockedKeys();
  const { file: f, chunk_size: chunk, recipients } = await post("/me/files");
  try {
    const raw = crypto.getRandomValues(new Uint8Array(32));
    const K = await aesKey(raw);
    const n = chunkCount(file.size, chunk);
    const hashes = new Array(n);
    let done = 0;
    await inParallel(n, async (i) => {
      const final = i === n - 1;
      const ct = await seal(K, chunkNonce(i, final), await readChunk(file, i, chunk), chunkAAD(f.org_id, f.id, i, final));
      hashes[i] = await sha256(ct);
      await putChunk(f.id, i, ct);
      onProgress(++done, n);
    });
    const meta = await seal(K, META_NONCE, utf8(JSON.stringify({ name: file.name, type: file.type, size: file.size })),
      utf8(`odrerir-meta-v1|${f.id}`));
    const manifest = utf8(JSON.stringify({
      v: 1, file_id: f.id, org_id: f.org_id, owner_id: f.owner_id, cipher: "AES-256-GCM",
      chunk_size: chunk, chunk_count: n, chunks_hash: b64(await sha256(concat(hashes))),
      owner_key: await wrapKey(raw, keys.kem.publicKey, f.id), meta: b64(meta),
      recipients: await Promise.all(recipients.map(async (r) =>
        ({ user_id: r.user_id, ...(await wrapKey(raw, unb64(r.kem_public), f.id)) }))),
    }));
    raw.fill(0);
    await post(`/me/files/${f.id}/finish`, {
      manifest: b64(manifest),
      sig_mldsa: b64(ml_dsa65.sign(manifest, keys.mldsa.secretKey, { context: SIG_CONTEXT })),
      sig_ed25519: b64(ed25519.sign(manifest, keys.ed.secretKey)),
    });
    return f.id;
  } catch (e) {
    // Say why in the workflow run's trace; the server cleans up later if this fails too.
    try { await del(`/me/files/${f.id}?reason=${encodeURIComponent(String(e.message).slice(0, 300))}`); } catch { /* see above */ }
    throw e;
  }
}

// verifyManifest checks a manifest's two signatures (ML-DSA-65 and
// Ed25519, both must hold) and that it names this very file.
export function verifyManifest(f, pub) {
  const data = unb64(f.manifest);
  const okDSA = ml_dsa65.verify(unb64(f.sig_mldsa), data, pub.mldsa, { context: SIG_CONTEXT });
  const okEd = ed25519.verify(unb64(f.sig_ed25519), data, pub.ed);
  if (!okDSA || !okEd) throw new Error("This file's signature is not valid.");
  const m = JSON.parse(new TextDecoder().decode(data));
  const id = f.id || f.file_id;
  if (m.v !== 1 || m.file_id !== id || m.org_id !== f.org_id || m.owner_id !== f.owner_id || m.chunk_size !== f.chunk_size) {
    throw new Error("This file's manifest does not match it.");
  }
  return m;
}

// openMeta decrypts a file's name, type and size with its key.
export async function openMeta(K, fileID, m) {
  return JSON.parse(new TextDecoder().decode(await open(K, META_NONCE, unb64(m.meta), utf8(`odrerir-meta-v1|${fileID}`))));
}

// openRaw checks a file's signatures and opens its key K (raw bytes).
// For the person's own files the signatures are checked against their own
// unlocked keys, not keys the server hands out. A reviewer checks them
// against the uploader's public keys and opens the key shared with them.
async function openRaw(f, keys, signer) {
  const m = verifyManifest(f, signer || { mldsa: keys.mldsa.publicKey, ed: keys.ed.publicKey });
  let wrapped = m.owner_key;
  if (signer) {
    const me = state.me.user.id;
    wrapped = (m.recipients || []).find((r) => r.user_id === me);
    if (!wrapped) throw new Error("This file was not shared with you.");
  }
  return { m, raw: await unwrapKey(wrapped, keys.kem.secretKey, f.id) };
}

async function openManifest(f, keys, signer) {
  const { m, raw } = await openRaw(f, keys, signer);
  const K = await aesKey(raw);
  raw.fill(0);
  return { m, K, meta: await openMeta(K, f.id, m) };
}

// ownKey opens the key K of one of the person's own files, as raw bytes
// (to share it with the key service when the track goes on sale).
export async function ownKey(f) {
  return (await openRaw(f, unlockedKeys(), null)).raw;
}

// list returns the person's files with their names, newest first.
export async function list() {
  const keys = unlockedKeys();
  const { files } = await get("/me/files");
  return Promise.all(files.map(async (f) => {
    try {
      return { ...f, ...(await openManifest(f, keys)).meta };
    } catch (e) {
      return { ...f, name: "(cannot be opened)", type: "", size: 0, problem: e.message };
    }
  }));
}

export async function getChunk(base, idx) {
  for (let attempt = 1; ; attempt++) {
    const res = await fetch(`${base}/chunks/${idx}`, { credentials: "same-origin", cache: "no-store" });
    if (res.ok) return new Uint8Array(await res.arrayBuffer());
    if (attempt >= RETRIES || (res.status < 500 && res.status !== 429)) throw new Error("Downloading a chunk failed.");
    await new Promise((r) => setTimeout(r, 500 * attempt));
  }
}

// download fetches and decrypts one of the person's files and returns it
// as a Blob. Each chunk is checked: a changed, swapped, missing or extra
// chunk fails.
export const download = (f, onProgress) => fetchFile(f, null, `/api/v1/me/files/${f.id}`, onProgress);

// reviewDetails opens the name and type of a file waiting for review.
export async function reviewDetails(f) {
  return (await openManifest(f, unlockedKeys(), signerOf(f))).meta;
}

// downloadForReview fetches and decrypts a file shared with a reviewer.
export const downloadForReview = (f, onProgress) => fetchFile(f, signerOf(f), `/api/v1/reviews/${f.id}`, onProgress);

// openForPlay opens one of the person's own files (or, with review set,
// a file shared with them for review) for the player, which streams and
// decrypts it chunk by chunk like a bought track (see /sw.js).
export async function openForPlay(f, review = false) {
  const { m, K, meta } = await openManifest(f, unlockedKeys(), review ? signerOf(f) : null);
  return {
    id: f.id, org: m.org_id, key: K, chunkSize: m.chunk_size, count: m.chunk_count,
    size: meta.size, type: meta.type || "application/octet-stream",
    base: review ? `/api/v1/reviews/${f.id}` : `/api/v1/me/files/${f.id}`,
  };
}

const signerOf = (f) => ({ mldsa: unb64(f.owner_mldsa_public), ed: unb64(f.owner_ed25519_public) });

async function fetchFile(f, signer, base, onProgress = () => {}) {
  const { m, K, meta } = await openManifest(f, unlockedKeys(), signer);
  const n = m.chunk_count;
  const parts = new Array(n);
  let done = 0;
  await inParallel(n, async (i) => {
    const final = i === n - 1;
    try {
      parts[i] = await open(K, chunkNonce(i, final), await getChunk(base, i), chunkAAD(m.org_id, f.id, i, final));
    } catch {
      throw new Error("This file has been changed or damaged.");
    }
    onProgress(++done, n);
  });
  return new Blob(parts, { type: meta.type || "application/octet-stream" });
}

export const remove = (id) => del(`/me/files/${id}`);
