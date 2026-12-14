// Wrapping a 32-byte key to an X-Wing (ML-KEM-768 + X25519) public key,
// in the format the server's key service uses (internal/xwing): the
// X-Wing ciphertext, then the key sealed with AES-256-GCM under the
// shared secret. Each shared secret is fresh, so the nonce is fixed.
import { ml_kem768_x25519 } from "../../vendor/noble/post-quantum/hybrid.js";
import { aesKey, seal, open, concat } from "./util.js";

const CT_SIZE = 1120;
const NONCE = new Uint8Array(12);

// sealTo wraps key to publicKey, bound to aad.
export async function sealTo(publicKey, key, aad) {
  const { cipherText, sharedSecret } = ml_kem768_x25519.encapsulate(publicKey);
  const sealed = await seal(await aesKey(sharedSecret), NONCE, key, aad);
  sharedSecret.fill(0);
  return concat([cipherText, sealed]);
}

// openSealed unwraps a key sealed to the holder of secretKey.
export async function openSealed(blob, secretKey, aad) {
  if (blob.length < CT_SIZE + 16) throw new Error("The key is damaged.");
  const shared = ml_kem768_x25519.decapsulate(blob.subarray(0, CT_SIZE), secretKey);
  try {
    return await open(await aesKey(shared), NONCE, blob.subarray(CT_SIZE), aad);
  } finally {
    shared.fill(0);
  }
}
