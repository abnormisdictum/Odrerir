# Security and delivery design

Status: **draft**, December 2026. Decisions recorded here were made in the project discussion. Anything marked *open* is not decided yet.

This document describes how Odrerir protects music while it is stored and streamed, how keys are handled, and how a leaked copy can be traced back to the listener it was sold to. It is written for people who are not cryptographers, with enough detail for whoever builds it.

## 1. What Odrerir is, for this document

- A **multi-tenant** music distribution server written in **Go**. Several labels or collectives (tenants) share one service, and their data must stay separate.
- Every user is an **artist**, a **listener**, or both. Every user has their own **key pair** (a public key anyone may see and a private key only they hold).
- Music is **streamed**: playback should start quickly and seeking should work, without decoding a whole file into memory.

## 2. Goals and non-goals

Goals:

1. Music is encrypted wherever it is stored and whenever it moves over a network.
2. The artist's private key never leaves the artist's device.
3. The server never needs to decrypt a whole track.
4. Each listener receives a copy that is unique to them, so a leaked copy can be traced.
5. The design keeps working when large quantum computers arrive ("harvest now, decrypt later" protection).
6. Storage cost stays close to one copy per track, however many copies are sold.

Non-goals (stated honestly):

- **We cannot stop copying.** Once a listener's device decrypts a track to play it, the sound can be recorded or copied. Encryption protects storage and transport. The watermark supports **tracing** a leak, not **preventing** it.
- We do not try to hide *that* a listener bought a track from the server operator. Purchases are business records.

## 3. Threat model (short)

| Who | What they might try | What protects against it |
|---|---|---|
| Someone who steals the storage (disk, bucket, backup) | Read the music | Every chunk is encrypted; track keys are only stored wrapped (encrypted) to other keys |
| Someone on the network | Listen in or tamper with a stream | TLS 1.3 with hybrid post-quantum key exchange, plus per-chunk authenticated encryption |
| An attacker recording traffic today to decrypt in 10+ years | Break the key exchange with a future quantum computer | ML-KEM-768 hybrid with X25519 for both TLS and key wrapping |
| A listener who shares a purchased track | Upload it somewhere | Per-listener A/B watermark identifies whose copy it was |
| Two or more listeners working together | Mix their copies to blur the watermark | Partly: depends on the code used to choose A/B patterns (*open*, see section 10) |
| A malicious or compromised server operator | Read music or forge licences | Artist key never on server; service key only inside an HSM/KMS; manifests and licences signed. Limit: the server does see the track key briefly at purchase time (section 9) |
| One tenant attacking another | Read another tenant's catalogue | Per-tenant master keys; a tenant's keys cannot unwrap another tenant's data |
| A forged or altered track or licence | Swap content or grant fake rights | ML-DSA + Ed25519 signatures on manifests and licences |

## 4. Cryptographic choices

### 4.1 Encrypting the audio (symmetric)

- **AES-256-GCM** is the default. It is fast on almost all current hardware because of built-in instructions (AES-NI on x86, the ARMv8 crypto extensions on ARM).
- **ChaCha20-Poly1305** is the fallback for devices without that hardware (some older or low-end phones), where it is faster and safer than software AES.
- Both are *authenticated* (AEAD): a tampered chunk fails to decrypt instead of producing garbage.

### 4.2 Post-quantum protection

- **Key exchange and key wrapping:** **ML-KEM-768** (FIPS 203) combined with **X25519**. Both must be broken to recover a key, so we are safe if either one holds. Go 1.24 and later provide `crypto/mlkem` and enable the hybrid **X25519MLKEM768** key exchange in `crypto/tls` by default.
- **Signatures:** **ML-DSA** (FIPS 204) for signing track manifests and licences, with **Ed25519** alongside for now. A signature is accepted only if both verify. *Open:* which Go implementation of ML-DSA to use (a vetted library, or the standard library if it offers one by the time we build); to be checked before implementation.

### 4.3 Streaming format: fixed-size chunks

Each audio file is cut into fixed-size chunks of about **64 KB**. Each chunk is encrypted as its own AEAD message.

- **Nonce** (the unique number each encryption needs) is built from the chunk index, the variant (A or B, see section 6) and a final-chunk flag. It is never random and never repeats under one key, because each (index, variant) pair is encrypted exactly once.
- **Final-chunk flag:** the last chunk is marked. If someone cuts the stream short, the player sees that no chunk was marked final and reports it as truncated.
- **Associated data:** track ID, tenant ID, chunk index, variant and the final flag are authenticated with each chunk, so chunks cannot be reordered, swapped between tracks or moved between tenants.
- **Benefits:** playback starts after the first chunk arrives; seeking means fetching the chunk that holds the wanted position; neither client nor server ever holds a whole decoded file in memory.

## 5. Key model

The person's first idea was for artists to upload their private key so the server could encrypt for them. We changed this so that **the artist's private key never leaves the artist**.

Keys involved:

| Key | Who holds it | Used for |
|---|---|---|
| Artist key pair | Artist's device (private part); server (public part) | Receiving a copy of each of the artist's own track keys |
| Listener key pair | Listener's device (private part); server (public part) | Receiving track keys for purchased music |
| Track key **K** | Random, one per track | Encrypting the track's chunks |
| Service key | Inside an HSM or cloud KMS, never exported | Wrapping track keys so the server can re-wrap them at purchase |
| Per-tenant master key | HSM/KMS | Envelope encryption of each tenant's stored keys and metadata; rotated on a schedule |
| Signing keys (ML-DSA + Ed25519) | Artist (manifest) and server (licences) | Proving a manifest or licence is genuine |

"Wrapping" a key means encrypting it to someone's public key, so only their private key can open it. A wrapped key is small (about 1 KB with the hybrid post-quantum scheme).

**Envelope encryption and rotation:** stored wrapped keys are themselves protected under the tenant's master key. Rotating the master key means re-wrapping these small keys, not re-encrypting any audio.

## 6. Per-listener copies: A/B watermarking

**Decision:** each listener gets their own copy, so leaks can be traced. We use **A/B watermarking**, chosen because it keeps storage at about two copies per track regardless of sales.

How it works:

1. Before encryption, the artist's client makes two versions of every chunk, **A** and **B**. Both sound the same to a listener, but carry a different hidden watermark mark.
2. Both versions of every chunk are encrypted under the track key K and stored.
3. When a listener buys the track, the server gives them a **pattern**: for each chunk, A or B. The pattern is derived from the listener and track IDs with a server secret, and recorded.
4. On delivery, the server sends the chunks that match that listener's pattern. It only picks which stored encrypted chunk to send, so **no decryption happens on the server**.
5. If a copy leaks, the watermark in each chunk is read back, the A/B sequence is rebuilt, and it is matched to the stored patterns.

Cost comparison (for one track that sells **1 million** copies, file size 10 to 30 MB):

| Approach | Storage | Monthly storage cost | Extra compute | Network egress |
|---|---|---|---|---|
| Full copy per listener | about 10 to 30 TB | about $150 to $700 | about $50 to $150 one time | same |
| **A/B variants (chosen)** | about 2 copies (20 to 60 MB) | negligible | watermarking done once, on the artist's device | same |

Egress (data sent to listeners) is the same in both cases, because each listener downloads one copy either way.

## 7. Sequences

### 7.1 Upload (artist)

1. The artist's client prepares the audio and splits it into chunks of about 64 KB.
2. It creates the A and B watermarked version of each chunk.
3. It generates a random track key **K**.
4. It encrypts every A and B chunk with K (AES-256-GCM, or ChaCha20-Poly1305 if needed), using the nonce and associated data rules in section 4.3.
5. It wraps K twice: once to the **artist's own public key** (so the artist can always recover their music), and once to the **service public key** whose private part lives in the HSM/KMS.
6. It writes a **manifest** (track ID, chunk count, chunk hashes, codec, the two wrapped keys) and signs it with ML-DSA and Ed25519.
7. It uploads the encrypted chunks, the wrapped keys and the signed manifest. The server checks the signatures and stores everything under the tenant's envelope keys.

The server never sees the plaintext audio or the artist's private key.

### 7.2 Purchase (listener)

1. The listener buys the track. Payment is confirmed.
2. The server asks the HSM/KMS to unwrap K using the service key, and to re-wrap K to the **listener's public key** (hybrid ML-KEM-768 + X25519).
3. The server assigns the listener's A/B pattern for this track and records it.
4. The server issues a **licence** (listener, track, rights, date) and signs it with ML-DSA and Ed25519.
5. The wrapped key (about 1 KB), the pattern reference and the licence are stored in the **listener's library**.

### 7.3 Playback (listener)

1. The player opens a TLS 1.3 connection (hybrid X25519MLKEM768).
2. It fetches the licence and the wrapped key from the library, checks the licence signatures and unwraps K with the listener's private key, on the device.
3. It requests chunks, starting from the first one or from the chunk that holds a seek position.
4. The server sends, for each requested index, the A or B encrypted chunk from that listener's pattern.
5. The player decrypts each chunk as it arrives, checks that index and final flag are right, and plays it. Playback starts after the first chunk.
6. If the stream ends without a chunk marked final, the player reports it as truncated.

## 8. Multi-tenancy

- Each tenant has its own master key in the HSM/KMS. A tenant's stored keys and metadata are envelope-encrypted under it.
- The tenant ID is included in the associated data of every chunk, so data cannot be moved between tenants unnoticed.
- Deleting a tenant's master key makes all their stored keys unreadable (crypto-shredding).

## 9. Known limits

- **Copying after decryption is possible.** Encryption protects storage and transport. The watermark is for tracing, not prevention.
- **The server briefly handles K at purchase time.** It happens inside the HSM/KMS where possible; if the provider cannot do unwrap-and-rewrap internally, K is in server memory for a moment. Either way, a fully compromised server could collect track keys.
- **One K per track is shared by all buyers.** A listener who extracts K from their device can decrypt *both* A and B chunks if they also get the stored encrypted chunks, which could help them defeat the watermark. Server access controls keep the stored A/B chunks private; per-buyer keys would need server-side re-encryption and are not planned.
- **Lost listener private key means a lost library**, unless a recovery option is added (see open questions).
- **Collusion.** Several listeners comparing copies can see where their chunks differ. How well tracing survives this depends on the pattern code.

## 10. Open questions

1. **A/B granularity:** one mark per 64 KB chunk, or per smaller segment? This sets how many listeners can be told apart and how much of a track a leak must contain to be traced.
2. **Watermark robustness:** does the mark survive transcoding (for example to low-bitrate MP3 or AAC), resampling, re-recording and trimming? Which watermarking method do we use?
3. **Codec:** FLAC, Opus, AAC or several? Chunk boundaries may need to line up with codec frames for clean seeking.
4. **Key recovery:** add a passphrase-wrapped backup of the listener's private key, a second device, or a social recovery scheme?
5. **HSM/KMS provider:** which one, whether it supports ML-KEM wrapping, and whether it can unwrap and re-wrap inside the device so K never reaches server memory. Until one is chosen, a software key service with one sealed X-Wing key per organization does this (chosen December 2026; see [listening](listening.md)).
6. **Collusion-resistant patterns:** use a traitor-tracing code (for example a Tardos code) to choose A/B patterns?
7. **ML-DSA implementation in Go:** which library, and when we can drop the Ed25519 companion signature.
