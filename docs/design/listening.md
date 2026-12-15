# Listening

Listeners find music, follow artists and each other, and play what they bought, in a layout like other streaming apps: a left menu with **Home**, **Search** and **Your library**, artist and profile pages, and a player bar at the bottom of every page that keeps playing while you move around. Everything stays inside the listener's own organization.

## Pages

| Page | What it shows |
| --- | --- |
| Home | "Jump back in" (your latest tracks), new tracks from artists you follow, new in the store, and the people you follow. |
| Search | As you type: artists, tracks and other listeners, matched by name or title. Buy, play or follow from the results. |
| Your library | Every track you bought, with Play and Play all, why a track cannot play yet, and whom you follow. |
| A person's page (`#/people/{id}`) | An **artist page** when they sell music (their tracks, Play, Buy), otherwise a profile. Followers and following, and a Follow button. "Your profile" in the menu opens your own. |
| Player bar | Cover, title and artist (links to the artist page), previous, play/pause, next, a seek bar, volume. Works with the keyboard's and the phone lock screen's media keys. |

Covers and pictures are gradients made from each track's or person's id, so nothing has to be uploaded.

Every menu item has a Material Symbols icon (Google, Apache License 2.0; only the icons used are copied into `web/static/js/icons.js`, so nothing loads from elsewhere). The side bar collapses to a rail of icons with the button next to the logo; each device remembers the choice. On phones the side bar is a menu instead.

## Privacy between members

- People see each other's **name** only. Emails are never shown on these pages and never searched, so they cannot be guessed. A person without a name shows as "Unnamed member", and an artist without one as "Unnamed artist" in the store (this also changed the store, which used to show the email).
- What someone bought is never shown to anyone else.
- Following, profiles and search only ever reach enabled members of the caller's own organization, checked against their current organization on every request.
- Track titles are shown to people who may buy or listen; the Buy button only to those who may buy.

## Playing a bought track

The [security design](security-and-delivery.md) (7.2) has a key service wrap each track's key K to its buyers. The person chose a **software key service** for now (December 2026), until an HSM or cloud KMS is chosen.

1. **Organization key.** Each organization gets its own service key: an X-Wing (ML-KEM-768 + X25519) key pair, made the first time it is needed. The private seed is sealed with the server's master key (AES-256-GCM) and stored in `org_service_keys`; the server's database role cannot change or delete it.
2. **Artist shares K.** When an artist puts a track on sale, their browser opens K from their own signed manifest, wraps it to the organization's service key (bound to the organization and the track) and sends it with the listing (`PUT /me/tracks/{id}`, field `service_key`). The server checks that it opens. A listing cannot be on sale without it (database check `listings_on_sale_needs_key`), so a successful payment alone completes a purchase: nobody has to approve or unlock anything afterwards. Listings put on sale before this rule went off sale until the artist saves them again; anyone who already bought one gets their key at that moment.
3. **Grant.** Once a purchase is paid, the key service opens K and wraps it again to the buyer's X-Wing public key, bound to the organization, the track and the buyer. If the buyer has no encryption key yet, or the artist has not shared K yet, the grant waits; it happens as soon as both exist (when the key is made, when the artist shares, and every minute in the background). The library says which of the two it is waiting for.
4. **Play.** The player fetches the signed manifest, the artist's public signing keys and the wrapped K (`GET /me/library/{id}`). It checks both signatures (ML-DSA-65 and Ed25519), opens K with the listener's own private key (unlocked with their passphrase, on the device) and hands it to the page's **service worker** as a non-extractable key.
5. **Stream.** The `<audio>` element plays `/stream/{track}`. The service worker answers each byte range the browser asks for by fetching only the encrypted chunks that hold those bytes (`GET /me/library/{id}/chunks/{n}`, a few ahead), decrypting and checking each one, and passing the audio on. Playback starts after the first chunk, seeking fetches only what is needed, no whole track is ever held in memory, and every format the browser plays works (tested: WAV, FLAC, Ogg Opus, MP3). The same worker streams the person's own files (My files) and files shared with a reviewer; it fetches chunks only from those three kinds of address. The worker keeps the last 48 decrypted chunks, so seeking back is instant too.

   To start **with no noticeable delay**, the player gets ready before the click: when the pointer reaches (or the keyboard focuses) a play button, it opens that track's key and has the worker decrypt its first 8 chunks; while a track plays, the next one in the queue is readied the same way. The first click also plays a moment of silence at once, so the browser allows sound even when the key takes a moment to open.

   **Trusted certificate needed for streaming.** Browsers start service workers only on a server whose certificate they trust. With a self-signed certificate (or in some private modes) there is no worker: the player then decrypts the whole track before it plays (16 chunks at a time) and says why once. Use a certificate from Let's Encrypt (ACME) or upload a trusted one in the server settings.

The server only ever sends encrypted chunks to the browser. Chunk requests check, every time, that the caller bought the track, that its key is ready, that they may listen, and that it belongs to their organization.

### The trade-off of the software key service

Someone who has **both** the database and the server's master key can open the service key and so the keys of tracks on sale. The design already noted (section 9) that the server handles K at purchase time; an HSM would keep the service key itself out of reach. The key service sits behind `keyservice.Service` (`PublicKey`, `Check`, `Rewrap`), so an HSM or KMS can replace it without changing the browser or the stored format.

### Post-quantum

| Part | Protection |
| --- | --- |
| K wrapped to the service key and to each buyer | X-Wing (ML-KEM-768 + X25519), then AES-256-GCM |
| Service key at rest | AES-256-GCM under the master key |
| Manifest signatures | ML-DSA-65 and Ed25519, both must hold |
| Chunks | AES-256-GCM, bound to organization, track, index and final flag |

The Go X-Wing code (`internal/xwing`) is checked against a vector made by the browser's library.

### Security policy changes

The page's policy now allows `worker-src 'self'` (the service worker), `media-src 'self' blob:` (its `/stream/` answers), and one Trusted Types policy, `odrerir-sw`, which accepts exactly the address `/sw.js` and nothing else.

## API

- `GET /api/v1/search?q=` (1 to 100 characters): `artists`, `people`, `tracks`.
- `GET /api/v1/people/{id}`: the person, their tracks on sale, following, followers.
- `PUT` / `DELETE /api/v1/people/{id}/follow`; `GET /api/v1/me/following`.
- `GET /api/v1/me/library`: now also `artist_id` and `waiting_for` (`your_key` or `artist`).
- `GET /api/v1/me/library/{id}` and `…/chunks/{n}` ("Listen to published music").
- `GET /api/v1/me/service-key`, `PUT /api/v1/me/tracks/{id}` with `service_key` ("Sell music").

## Not yet

- A/B watermark variants per listener (the nonce and associated data keep the variant byte for them).
- A signed licence per purchase (section 7.2, step 4).
- Playlists, likes, queues you edit, and cover art uploads.
- An HSM or cloud KMS in place of the software key service.
