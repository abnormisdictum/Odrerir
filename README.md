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

The platform foundation is in place: a multi-tenant server with a web interface, accounts for system administrators, organization administrators and members, two-factor authentication, single sign-on, file storage (SeaweedFS) with optional backup copies, guided setup and settings backups, all managed in the browser. The music pipeline (upload, encryption, purchase and playback) described in the [security and delivery design](docs/design/security-and-delivery.md) is the next step and is not built yet.

How the platform is built, and why, is in [docs/design/platform.md](docs/design/platform.md), and file storage in [docs/design/storage.md](docs/design/storage.md).

## Try it on your computer

You need [Docker Desktop](https://www.docker.com/products/docker-desktop/) and nothing else. No command line is needed.

1. Download this repository: on GitHub, press **Code**, then **Download ZIP**, and unzip it.
2. Start Docker Desktop.
3. In the unzipped folder, double-click:
   - **Start Odrerir.command** on a Mac (the first time, right-click it and choose **Open**, because it is not from the App Store),
   - **Start Odrerir.bat** on Windows,
   - **start-odrerir.sh** on Linux.

   The first start downloads Odrerir and takes a few minutes. It creates all passwords, keys and certificates by itself. When it is ready, your browser opens <https://localhost:8443>.
4. Create the system administrator account on the welcome page. **Do this right away:** until it exists, whoever opens the page first can create it.
5. A guided setup follows: your two-factor authentication, your name and colours, the server's web address and certificate, connection security, backup copies of files, and your first organization. At the end it offers a settings backup to download.

Your browser will warn that the certificate is not trusted. That is expected at first: the server made its own certificate. Choose to continue. In the guided setup (or later under **System → Server settings**) you can switch to a free Let's Encrypt certificate or upload your own.

Use a current browser: Chrome or Edge 131+, Firefox 132+, or Safari 26+. Older browsers cannot connect, because the server only accepts post-quantum key exchange. You can allow older browsers under **Server settings**, without post-quantum protection for them.

To stop Odrerir, stop it in Docker Desktop (Containers → odrerir → Stop). Your data stays. Deleting the odrerir volumes in Docker Desktop deletes the data for good.

### What you can do

Everything is set up in the web interface:

- **System administrator:** a guided first-run setup; the web address and certificate (self-made, Let's Encrypt, or your own); post-quantum-only connections; where backup copies of files go (the bundled backup store or another S3 server); create organizations (each gets its first admin and a set-password link); add other system administrators; join an organization as a member or admin; require two-factor authentication for everyone; check and test file storage; download and restore settings backups; see the activity log for the whole platform.
- **Organization administrator:** a guided setup at first sign-in; add people and give them set-password links; make them admins or members; disable them; reset a password or a lost phone; require two-factor authentication or single sign-on; keep a backup copy of the organization's files; connect an OpenID Connect identity provider (Microsoft Entra ID, Google Workspace, Okta, Keycloak and others); download and restore the organization's settings; see its activity log.
- **Everyone:** a short welcome at first sign-in; change name and password; turn two-factor authentication on or off (unless required); see and end sessions; choose a light, dark or system theme with one of 20 accent colours.

### Settings backups

**Backup and restore** (for the whole platform under System, or for one organization) downloads the settings as a YAML file and restores them from one. Accounts and music files are not in it. Private keys, storage keys and single sign-on secrets are only included if you give a passphrase, and then encrypted with it (Argon2id and AES-256-GCM). Restoring applies the same checks as the settings pages.

## Running it on a server

Do the same as above on the server. Then, in **System → Server settings**:

- Set the **web address** people will use, such as `https://music.example.org`.
- For a **Let's Encrypt** certificate, the name must point at the server and port 443 on the internet must reach the server's port 8443 (a port forward on the router or firewall).
- For **backup copies**, choose another S3 storage server on another machine or site, for real protection.

On the server's own computer, <https://localhost:8443> always works with the self-made certificate, even if the address or certificate is set wrong, so settings can always be repaired.

Back up the Docker volumes `secrets`, `pgdata` and `storage` together: `secrets` holds the master key that protects two-factor secrets, private keys and SSO client secrets.

Two settings stay outside the web interface, because they are about the machine rather than Odrerir: the port (`ODRERIR_PORT`, default 8443) and a read-only database replica (`ODRERIR_DB_READ_URL`). Put them in a file named `.env` next to `compose.yaml` if you need them.

### Growing later

- **Database replication:** the server already keeps reads and writes on separate connection pools. Add a PostgreSQL streaming replica, set `ODRERIR_DB_READ_URL` to it, and restart.
- **More servers:** the web server keeps settings in the database, not on disk, so several copies can run behind a load balancer that passes TLS through.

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
