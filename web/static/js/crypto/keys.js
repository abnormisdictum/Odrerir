// A person's encryption keys. They are made in the browser and never leave
// it unencrypted: the server keeps the public keys, and the private keys
// sealed with a key derived from the person's passphrase (Argon2id, then
// AES-256-GCM). Unlocked keys live only in this page's memory, and only
// for the account that unlocked them: after signing in as someone else
// they count as locked, so nobody's keys are ever used for another account.
//
// Keys: X-Wing (ML-KEM-768 + X25519) to receive file keys, ML-DSA-65 and
// Ed25519 to sign manifests. All three come from 32-byte seeds.
import { ml_kem768_x25519 } from "../../vendor/noble/post-quantum/hybrid.js";
import { ml_dsa65 } from "../../vendor/noble/post-quantum/ml-dsa.js";
import { ed25519 } from "../../vendor/noble/curves/ed25519.js";
import { argon2idAsync } from "../../vendor/noble/hashes/argon2.js";
import { get, post, put } from "../api.js";
import { b64, unb64, utf8, aesKey, seal, open } from "./util.js";
import { state } from "../app.js";

const KDF = { t: 3, m: 64 * 1024, p: 1 };
const BUNDLE_AAD = utf8("odrerir-keys-v1");

let unlocked = null; // { kem, mldsa, ed, owner }

const signedIn = () => state.me?.user?.id || null;

// current returns the signed-in person's unlocked keys, or null.
export function current() {
  if (unlocked && unlocked.owner !== signedIn()) lock();
  return unlocked;
}
export const isUnlocked = () => current() !== null;
export function lock() { unlocked = null; }

const own = (k) => ({ ...k, owner: signedIn() });

// remote returns the saved keys, or null if the person has none yet.
export async function remote() {
  try { return await get("/me/keys"); } catch (e) { if (e.status === 404) return null; throw e; }
}

function fromSeeds(seeds) {
  const kem = ml_kem768_x25519.keygen(seeds.slice(0, 32));
  const mldsa = ml_dsa65.keygen(seeds.slice(32, 64));
  const edSecret = seeds.slice(64, 96);
  return { kem, mldsa, ed: { secretKey: edSecret, publicKey: ed25519.getPublicKey(edSecret) } };
}

async function passKey(pass, salt, params) {
  const raw = await argon2idAsync(utf8(pass), salt, { ...params, dkLen: 32 });
  return aesKey(raw);
}

async function sealSeeds(seeds, pass) {
  const salt = crypto.getRandomValues(new Uint8Array(16));
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const data = await seal(await passKey(pass, salt, KDF), iv, seeds, BUNDLE_AAD);
  return utf8(JSON.stringify({ v: 1, kdf: "argon2id", ...KDF, salt: b64(salt), iv: b64(iv), data: b64(data) }));
}

// create makes new keys, saves them, and unlocks them.
export async function create(pass) {
  const seeds = crypto.getRandomValues(new Uint8Array(96));
  const k = fromSeeds(seeds);
  await post("/me/keys", {
    kem_public: b64(k.kem.publicKey), mldsa_public: b64(k.mldsa.publicKey), ed25519_public: b64(k.ed.publicKey),
    private_bundle: b64(await sealSeeds(seeds, pass)),
  });
  unlocked = own(k);
}

// unlock opens the saved private keys with the passphrase.
export async function unlock(pass) {
  const saved = await remote();
  if (!saved) throw new Error("You have no encryption key yet.");
  const bundle = JSON.parse(new TextDecoder().decode(unb64(saved.private_bundle)));
  if (bundle.v !== 1 || bundle.kdf !== "argon2id") throw new Error("Your key was saved in an unknown format.");
  let seeds;
  try {
    seeds = await open(await passKey(pass, unb64(bundle.salt), { t: bundle.t, m: bundle.m, p: bundle.p }), unb64(bundle.iv), unb64(bundle.data), BUNDLE_AAD);
  } catch {
    throw new Error("That passphrase is not right.");
  }
  const k = fromSeeds(seeds);
  if (b64(k.kem.publicKey) !== saved.kem_public) throw new Error("Your saved keys do not match. Contact an administrator.");
  unlocked = own(k);
}

// changePassphrase seals the unlocked keys with a new passphrase.
export async function changePassphrase(oldPass, newPass) {
  await unlock(oldPass);
  const saved = await remote();
  const bundle = JSON.parse(new TextDecoder().decode(unb64(saved.private_bundle)));
  const seeds = await open(await passKey(oldPass, unb64(bundle.salt), { t: bundle.t, m: bundle.m, p: bundle.p }), unb64(bundle.iv), unb64(bundle.data), BUNDLE_AAD);
  await put("/me/keys/bundle", { private_bundle: b64(await sealSeeds(seeds, newPass)) });
}
