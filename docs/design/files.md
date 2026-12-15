# Encrypted files

Every member of an organization has an encrypted folder under **My files**. Any file of any format and size can be stored there. The server only ever holds ciphertext: it never sees a file's contents, name, type or key.

## Keys

- On first use (or in the first-run setup), the browser makes three key pairs from fresh random seeds:
  - X-Wing (ML-KEM-768 + X25519), to receive file keys;
  - ML-DSA-65 and Ed25519, to sign file manifests.
- The public keys go to the server.
- The seeds are sealed with the person's passphrase (Argon2id, 64 MiB, 3 passes, then AES-256-GCM) and only that sealed copy is stored.
- Unlocked keys live only in the open page's memory. **Lock** or closing the tab forgets them.
- A lost passphrase cannot be recovered; the page says so before the key is made. Recovery is an open question in the security design.
- Keys cannot be replaced once made (that would orphan existing files). The passphrase can be changed.

## Upload

1. The browser asks for a new file id (`POST /api/v1/me/files`).
2. It reads the file one chunk at a time with `File.slice` (64 KB, 256 KB or 1 MB, as the organization's [workflow](workflow.md) says), so memory use stays small for any size. An empty file becomes one empty chunk.
3. Each chunk is encrypted with a fresh random file key K (AES-256-GCM):
   - nonce = chunk index (8 bytes) ‖ variant (1 byte, 0 for now) ‖ final flag (1 byte) ‖ 2 zero bytes;
   - associated data = `odrerir-chunk-v1|org|file|index|variant|final`.
   So a chunk cannot be moved, swapped into another file, or used to cut a file short.
4. Chunks go up four at a time (`PUT …/chunks/{n}`), with retries. The server stores them at `users/<owner>/files/<file>/<n>` in the organization's bucket (and in the backup store if the organization keeps backup copies), and records each chunk's SHA-256.
5. The browser encrypts the name, type and size under K, wraps K to the owner's X-Wing public key and to every reviewer in the workflow, and signs a manifest with both ML-DSA-65 (context `odrerir-manifest-v1`) and Ed25519.
6. `POST …/finish`: the server checks both signatures, that the manifest names this file, owner and organization, and that its chunk count and chunk hash match exactly the chunks it stored. Only then is the file ready.

Uploads not finished in time (24 hours by default; set in the workflow) are deleted automatically. A finished file then moves through the organization's [upload workflow](workflow.md).

## Download and play

- The browser checks the manifest's signatures against the person's **own unlocked keys**, not keys the server supplies, so the server cannot swap in a manifest.
- It unwraps K, fetches the chunks and decrypts each one. Any changed, missing, reordered or extra chunk fails decryption.
- **Play** (and **Listen** on Reviews) uses the player bar at the bottom of the page, like bought tracks: the service worker streams the file and decrypts only the chunks being played, so it starts at once and seeks instantly (see [listening](listening.md)). Several files play one after another.
- **Download** decrypts the whole file in the page and saves it under its original name.

## Not yet built

- A/B watermark variants (the nonce already reserves the variant byte).
- Saving very large files straight to disk.
