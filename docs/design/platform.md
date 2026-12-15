# Platform foundation

This document describes the server, database and web interface that everything else in Odrerir builds on: tenants, accounts, sign-in and administration. The music pipeline is in [security-and-delivery.md](security-and-delivery.md) and is not built yet.

## 1. Shape

| Part | What it is |
|---|---|
| Server | One Go binary (`cmd/odrerir`). It serves the REST API under `/api/v1` and the web interface, over HTTPS only. |
| Web interface | Plain HTML, CSS and JavaScript modules in `web/static`, embedded in the binary. No framework, no build step, nothing loaded from other sites. |
| Database | PostgreSQL 18. Two connection pools (read-write and read-only) so a replica can be added by setting one variable. |
| Deployment | `compose.yaml`: a one-time secrets step, PostgreSQL, a one-time migration step, and the server. |

Code is split into small packages that each do one job: `password` (Argon2id), `totp` (RFC 6238), `token` (random tokens and their hashes), `secretbox` (sealing secrets at rest), `certs`, `tlsconf`, `safehttp` (outbound calls that cannot reach internal addresses), `ratelimit`, `clientip` (the visitor's address behind a reverse proxy), `sso` (OpenID Connect), `store` (all SQL), `auth` (policy rules) and `api` (HTTP handlers).

## 2. Tenants and roles

- An **organization** is a tenant. Every member account belongs to exactly one organization; the database enforces it.
- **System administrators** manage all organizations. A system administrator can also be a member or admin of one organization (System admins → their organization); their platform rights do not change, and an organization admin cannot change, reset or disable them. They always use two-factor authentication, and they are never forced onto SSO, so they can repair a broken SSO setup.
- **Organization administrators** manage their own organization only. Every organization route checks that the organization in the URL is the caller's own (or that the caller is a system administrator), and every query on tenant data includes the organization ID.
- **Members** manage their own account.

Sign-ups are closed unless an organization's admin opens them (Security policy > "Let people sign up by themselves", off by default). Then anyone with the organization's join link (`#/join/<short name>`) can make an account with a password. They become a plain member with only the **listener** role (listen and buy); an admin gives more roles under People. The sign-up answer is the same whether or not the email already had an account, so it reveals nobody's account; it shares the sign-in rate limit, and an organization that requires single sign-on takes new people through its identity provider instead. Email addresses are not verified yet (Odrerir sends no email). Every new member, however they join, starts as a listener. Otherwise accounts are created by an administrator, who gets a one-time set-password link (valid 72 hours) to pass on. The token is in the URL fragment (`#/setup/...`), which browsers never send to the server, so it stays out of logs. The very first system administrator is created on the welcome page of a new server. As the project owner chose (14 December 2026), this needs no setup code: whoever opens a new server first creates the account. The database allows only one first administrator, so two people racing cannot both get one, and the server log and README say to finish this step right away.

## 3. Sign-in

- **Passwords:** Argon2id (64 MiB, 3 passes, 2 lanes), 12 to 256 characters, no composition rules (NIST SP 800-63B). At most four hashes run at once, so a flood of sign-ins cannot exhaust memory. Unknown emails take the same time as wrong passwords. Ten wrong passwords lock out the visitor who typed them (their address, or their IPv6 /64) from that account for 15 minutes; the account owner and everyone else can still sign in, so knowing someone's email address is not enough to lock them out. A new password clears every lockout. Sign-in attempts are also rate-limited per address.
- **Two-factor authentication:** TOTP with a 256-bit secret, sealed at rest. A code works only once, even across several servers (the last used time step is updated atomically). Ten single-use recovery codes of 80 bits each, stored as hashes. More than five wrong codes in a minute end the sign-in attempt.
- **Single sign-on:** OpenID Connect authorization code flow with PKCE, state and nonce, one identity provider per organization. The client secret is write-only in the API and sealed at rest. People are matched by the provider's subject, then by verified email within the same organization; new people get a member account. The provider address is fetched through a client that refuses private and loopback addresses (SSRF protection).
- **Sessions:** a 256-bit random token in a `__Host-` cookie (Secure, HttpOnly, SameSite=Strict); only its SHA3-256 hash is stored. One hour idle timeout, 12 hours at most. A session moves through stages (`mfa` → `full`, or `enroll` → `full`), and gets a new token at each step.

### Forcing 2FA or SSO

- A system administrator can require two-factor authentication for everyone. An organization administrator (or a system administrator) can require it for one organization, and can require SSO for one organization.
- Policies apply **at once**, on the next request, not at the next sign-in: when 2FA becomes required, people without it are sent to set it up before they can do anything else; when SSO becomes required, password sessions end.
- SSO can only be required once a provider is enabled and the admin has signed in through it once, so nobody locks their organization out by mistake.
- People who sign in through SSO are not asked for a second code here: their identity provider is responsible for it.

## 4. Protecting the API

- Every request: per-address rate limit, a 64 KB body limit, JSON only, unknown fields refused.
- **Visitor addresses behind a reverse proxy:** limits, lockouts, the log and the audit trail use the address a request comes from. Behind a reverse proxy (Pangolin, Traefik, Caddy, nginx) that would be the proxy for everyone, so the system administrator names the proxy in Server settings > Reverse proxy (addresses or networks, nothing wider than /8 or IPv6 /32). Only requests from a named proxy may say, in `X-Forwarded-For`, which visitor they carry; Odrerir reads that header from the nearest hop outwards and takes the first address that is not a named proxy, so a visitor cannot pass off a made-up address (`internal/clientip`). The page shows where the administrator's own request came from to make this easy. IPv6 visitors are counted per /64.
- Every state-changing request must come from the site's own origin (CSRF protection), on top of SameSite=Strict cookies.
- Headers: a strict Content-Security-Policy (only this site's own scripts, styles and fonts, no inline code, Trusted Types so no HTML strings can reach the page), HSTS, no framing, no referrer, no caching of API responses.
- The web interface never builds HTML from strings, so data cannot become markup.
- Errors shown to people are generic; details go to the server log. The log records method, path, status and timing, never bodies, query strings or headers.
- An append-only activity log records sign-ins, failures and every administrative change.

## 5. Protecting the database

- The server connects as `odrerir_app`, which can read and write rows but cannot change the schema, and can only add to the activity log, never change or delete it. Migrations run in a separate one-time step as the owner; the server never sees the owner password.
- PostgreSQL accepts only TLS connections with SCRAM-SHA-256 passwords, and is on an internal Docker network with no route to the outside.
- IDs are random UUIDs, so they cannot be guessed or counted.
- Secrets in the database (TOTP seeds, SSO client secrets) are sealed with AES-256-GCM under a master key kept outside the database, and bound to their row so a sealed value cannot be copied to another account.

## 6. Post-quantum protection

The rule is: post-quantum or hybrid wherever a standard exists, 256-bit symmetric keys, and where no post-quantum standard exists, the strongest standard option, written down here.

| Where | What we use | Post-quantum? |
|---|---|---|
| Browser to server, key exchange | TLS 1.3, X25519MLKEM768 only (hybrid ML-KEM-768) | Yes |
| Server to PostgreSQL, key exchange | TLS 1.3, X25519MLKEM768 only | Yes |
| Server to PostgreSQL, authentication | ML-DSA-65 key, pinned certificate | Yes |
| TLS encryption (both links) | AES-256-GCM or ChaCha20-Poly1305 only | Yes (256-bit keys) |
| Secrets at rest | AES-256-GCM | Yes (256-bit key) |
| Token hashes | SHA3-256 | Yes |
| Passwords | Argon2id | No standard exists; memory-hard hashing is the best option, and quantum search gives at most a square-root speed-up |
| Browser to server, authentication | ECDSA P-384 certificate | **No.** Browsers do not accept ML-DSA certificates yet |
| TOTP codes | HMAC-SHA1 with a 256-bit secret | Authenticator apps only support HMAC-SHA1; HMAC does not rely on SHA-1's collision resistance |
| Server to identity provider | TLS; hybrid post-quantum offered first | Only if the provider supports it |
| Server to payment providers (Stripe, PayPal, Mollie) | TLS; hybrid post-quantum offered first | Only if the provider supports it. These calls carry the artist's secret API key |
| Server to Let's Encrypt (when chosen) | TLS; Go's defaults, hybrid post-quantum offered first | Only if Let's Encrypt supports it. Carries no secrets, only signed certificate requests |
| Behind a reverse proxy (such as Pangolin) | The browser talks to the proxy, the proxy to Odrerir | Browser to proxy depends on the proxy; proxy to Odrerir is post-quantum, because Odrerir accepts nothing else |
| Identity provider's ID tokens | RSA or ECDSA, chosen by the provider | **No.** Not under our control |

Notes:

- Older browsers without ML-KEM cannot connect. Turning off "Post-quantum protection only" in Server settings lets them in with classical X25519, at the cost of post-quantum protection for them.
- Go does not let programs pick TLS 1.3 cipher suites and prefers AES-128-GCM. We change Go's internal preference list, which the Go team keeps reachable for this purpose (`internal/tlsconf/ciphers.go`); a test fails if a future Go release stops honouring it.
- The PostgreSQL certificate's own signature is ECDSA from a throw-away key, because Go 1.27 does not yet advertise ML-DSA for certificate signatures and OpenSSL then refuses the certificate (checked again on Go 1.27.5 in December 2026: `crypto/tls` still leaves ML-DSA out of `signature_algorithms_cert`, go.dev/issue/82536). That signature carries no trust: the server pins the exact certificate, and the handshake is authenticated with its ML-DSA-65 key.
- Browsers still accept no post-quantum certificates (December 2026). Chrome and Let's Encrypt are working towards Merkle Tree Certificates, with Let's Encrypt aiming for production in 2027; we will switch when browsers accept them.
- Go 1.27 has ML-DSA in its standard library (`crypto/mldsa`), which answers open question 7 of the delivery design.

## 7. Settings and guided setup

Everything an administrator decides is set in the web interface and kept in the database, so nothing needs a command line or a file edit.

- **Server settings** (web address, certificate source, post-quantum switch, backup store) are one JSON document in `server_settings`, sealed with the master key because it can hold a private key and storage keys. Changes apply at once: the TLS configuration is swapped for the next handshake (`internal/webtls`), and the backup store and web address are swapped in memory (`api.Apply`).
- **Certificates:** the server makes its own certificate (ECDSA P-384) for its address plus localhost; Let's Encrypt certificates and account keys are cached in the database too (`cert_cache`, sealed). Names other than the base URL (such as the server's IP address) always get the self-made certificate, and the API accepts a request whose Origin is either the base URL or the address the request was sent to (its Host), the same rule as Go's cross-origin protection. So a new server can be set up by its IP address, and a wrong base URL or certificate can be repaired from any computer.
- If saved settings cannot be applied at start (for example a broken uploaded certificate), the server starts with the defaults and logs why, instead of locking everyone out.
- **First start:** the welcome page asks for the base URL first, then creates the first system administrator; the base URL is saved only if that account was created.
- **Guided setup:** each person, organization and the platform has a `setup_done` flag. Until it is set, the web interface shows the matching guided setup (the person's own first, then the platform's or the organization's). The steps reuse the cards of the normal settings pages, so each setting has one code path and one set of checks.
- **Settings backups** are YAML files (`internal/backup`). Secrets are only included with a passphrase, sealed with AES-256-GCM under an Argon2id key (64 MiB, 3 passes). Restoring runs every part through the same checks as the settings pages, and stops at the first problem, saying what was already applied. Organizations are matched by short name; a backup holds no accounts.
- What stays in the environment: the port, database connection details (made by `init-secrets`) and an optional read replica, because they are about the machine, not about Odrerir.

## 8. Not done yet

- Object storage (SeaweedFS) is wired in with optional backup copies and failover (see [storage.md](storage.md)), and holds each member's encrypted files (see [files.md](files.md)).
- No email: set-password links are shown to the administrator to pass on.
- Passkeys (WebAuthn) are not offered yet.
- Rate limits are kept per server; with several servers each keeps its own (account lockout is in the database and is shared).
