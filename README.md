# Odrerir

**By the people, for the listeners, of the artists.**

Odrerir is a new way of distributing music. It is at an early stage: this repository holds the idea, the decisions as we make them, and the first software.

## The idea

In Norse myth, Odrerir (Old Norse *Óðrerir*, said OH-dreh-reer) is the vessel that held the mead of poetry. Odin carried the mead out of the mountain where it was hidden and poured it out for every poet in the world.

That is what we want for music. Creative work was never meant to be locked away. Odrerir aims to carry your music to the people who want to hear it, on terms you can read and understand, with credit where it belongs. We are the vessel. The artist is the one who makes the music.

What we care about:

- **Artists first.** We talk about what you get, not what we take.
- **Plain about money and rights.** When there are fees or splits, they will be stated up front, in numbers.
- **Listeners matter too.** Distribution should serve the people listening, not only the stores in between.

## Status

The platform foundation is in place: a multi-tenant server with a web interface, accounts for system administrators, organization administrators and members, two-factor authentication, single sign-on, and file storage (SeaweedFS) with optional backup copies. The music pipeline (upload, encryption, purchase and playback) described in the [security and delivery design](docs/design/security-and-delivery.md) is the next step and is not built yet.

How the platform is built, and why, is in [docs/design/platform.md](docs/design/platform.md), and file storage in [docs/design/storage.md](docs/design/storage.md).

## Try it on your computer

You need [Docker Desktop](https://www.docker.com/products/docker-desktop/) (or Docker Engine with Compose) and nothing else.

1. Download this repository and open a terminal in its folder.
2. Start everything:

   ```
   docker compose up -d
   ```

   The first start takes a few minutes while the server is built. It creates all passwords, keys and certificates by itself; there is nothing to fill in.
3. Find the one-time setup link:

   ```
   docker compose logs app
   ```

   It looks like `https://localhost:8443/#/bootstrap/...`. Open it, and create the system administrator account.
4. Sign in at <https://localhost:8443>. You will be asked to set up two-factor authentication with an authenticator app; system administrators always use it.

Your browser will warn that the certificate is not trusted. That is expected on your own computer: the server made its own certificate. Choose to continue. On a real server, use a real certificate (see below).

Use a current browser: Chrome or Edge 131+, Firefox 132+, or Safari 26+. Older browsers cannot connect, because the server only accepts post-quantum key exchange (see below).

To stop: `docker compose down`. Your data stays in Docker volumes; `docker compose down -v` deletes it for good.

### What you can do

- **System administrator:** create organizations (each gets its first admin and a one-time set-password link), add other system administrators, join an organization as a member or admin, require two-factor authentication for everyone, check and test file storage, require a backup copy of every organization's files, see the activity log for the whole platform.
- **Organization administrator:** add people and give them set-password links, make them admins or members, disable them, reset a password or a lost phone, require two-factor authentication or single sign-on for the organization, keep a backup copy of the organization's files (once a backup store is set up), connect an OpenID Connect identity provider (Microsoft Entra ID, Google Workspace, Okta, Keycloak and others), see the organization's activity log.
- **Everyone:** change name and password, turn two-factor authentication on or off (unless required), see and end sessions, and choose a light, dark or system theme with one of 20 accent colours.

## Running it on a server

Set these before `docker compose up -d`, in a file named `.env` next to `compose.yaml`:

| Setting | What it does | Default |
|---|---|---|
| `ODRERIR_PUBLIC_URL` | The address people use, such as `https://music.example.org` | `https://localhost:8443` |
| `ODRERIR_PORT` | The port on this machine | `8443` |
| `ODRERIR_HOSTNAMES` | Names for the self-made certificate (first start only) | `localhost,127.0.0.1` |
| `ODRERIR_TLS_CERT_FILE`, `ODRERIR_TLS_KEY_FILE` | Your own certificate and key, inside the container | the self-made one |
| `ODRERIR_TLS_PQ_ONLY` | `false` also lets older browsers connect, without post-quantum protection | `true` |
| `ODRERIR_DB_READ_URL` | A read-only PostgreSQL replica, when you add one | not set |
| `ODRERIR_S3_BACKUP_ENDPOINT` | The backup file store (see Storage below) | not set |

To get a free certificate automatically from Let's Encrypt instead, set `ODRERIR_ACME_DOMAIN` to your domain, publish the server on port 443 (`ODRERIR_PORT=443`) and give it a volume for `/var/lib/odrerir/acme`.

Back up the `secrets` volume together with the database: it holds the master key that protects two-factor secrets and SSO client secrets. Without it those cannot be read.

### Storage and backup copies

Files are kept in a SeaweedFS store that starts with everything else. To also keep backup copies on a second store, and read from it when the main one is down:

1. Add these two lines to `.env`:

   ```
   COMPOSE_PROFILES=backup
   ODRERIR_S3_BACKUP_ENDPOINT=https://storage-backup:8333
   ```

2. Run `docker compose up -d` again.
3. Sign in as a system administrator and open **Storage**: both stores should say "Working". **Test storage** writes and reads a small file in each.
4. Turn backup copies on for everyone (System → Security policy), or let each organization's admin turn them on under its own Security policy.

The bundled backup store runs on the same machine, which is good for trying it out. For real protection, run it on another machine and point `ODRERIR_S3_BACKUP_ENDPOINT` at it. Back up the `storage` volume like the database.

### Growing later

- **Database replication:** the server already keeps reads and writes on separate connection pools. Add a PostgreSQL streaming replica, set `ODRERIR_DB_READ_URL` to it, and restart.
- **More servers:** the web server keeps no state of its own, so several copies can run behind a load balancer that passes TLS through.

## For developers

The server is Go (1.27+), with the web interface (plain HTML, CSS and JavaScript, no build step) embedded in the binary.

```
go test ./...
go build ./cmd/odrerir
```

GitHub Actions run on every pull request and every push to `main`:

- **Test** (`.github/workflows/test.yml`): module checks, formatting, `go vet`, all tests with the race detector, and `govulncheck` for known vulnerabilities.
- **Docker image** (`.github/workflows/docker.yml`): starts the whole stack with `docker compose` and waits until it is healthy, then builds the image for amd64 and arm64. On `main` it publishes `ghcr.io/abnormisdictum/odrerir:edge`; a version tag such as `v1.2.0` publishes `:1.2.0` and `:1.2`.

## Contributing

There is no formal contribution process yet. Until there is, open an issue to propose an idea or report a problem.

Any contribution will be under the same license as the rest of the project (see below).

## License

Odrerir is free software, released under the [GNU General Public License v3.0](LICENSE). You may use, study, share and change it under the terms of that license.

The Fraunces and Instrument Sans fonts in `web/static/fonts` are under the SIL Open Font License; their license texts are next to them.
