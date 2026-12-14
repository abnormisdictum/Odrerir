# File storage

Odrerir keeps files (encrypted audio chunks, later artwork) in S3-compatible object storage. This note says which store ships with Odrerir, how backup copies and failover work, and what is left for later.

## 1. The store: SeaweedFS

Chosen on 14 December 2026 over Garage and RustFS (MinIO's free edition is no longer maintained).

- One container (`chrislusf/seaweedfs`, version pinned in `compose.yaml`) runs the whole store: master, volume server, filer and S3 gateway.
- Apache-2.0 licensed, actively developed, and grows from one container to many servers when needed.
- Files are encrypted at rest inside the store (`-filer.encryptVolumeData`), on top of Odrerir's own end-to-end encryption of audio.
- Anonymous usage reporting is switched off, and the store's network has no route to the internet anyway.

## 2. Protecting the link

- Only the S3 port (8333) is reachable, and only on the internal `storage` network that the web server shares. The master, volume and filer ports listen on the container's loopback interface only.
- The S3 port accepts TLS 1.3 only, with the hybrid post-quantum key exchange X25519MLKEM768 and a 256-bit cipher. Its certificate uses an ML-DSA-65 key and is pinned by the web server, as for the database (see `platform.md`, section 6).
- The web server has one S3 identity with its own random keys, made at first start by `init-secrets`. Anonymous access is off.
- Each organization has its own bucket (`org-<id>`), so one organization's file names can never point at another's files.

## 3. Backup copies and failover

A second, separate store can hold a copy of files: the bundled `storage-backup` service, or any S3-compatible server elsewhere. Backup copies are off until a system administrator chooses one under System → Server settings (or in the guided setup).

**Who decides**

- A **system administrator** chooses the backup store, and can require a backup copy for every organization (System → Server settings). Before a new backup store is saved, the server checks that it answers and accepts the keys.
- An **organization administrator** can turn on a backup copy for their own organization (Security policy → "Keep a backup copy of our files") once a backup store exists.

**What happens**

- When it is turned on, every existing file of the organization is copied to the backup store in the background.
- New files are written to both stores. If the backup store is down, the write still succeeds and the copy is queued; queued copies are retried with growing pauses (up to one hour). System → Storage shows how many are waiting.
- **Failover:** if the main store fails while a file is read, Odrerir reads the backup copy instead. A file that simply does not exist is not looked up in the backup.
- Writes need the main store. While it is down, new uploads fail with an error; reads keep working from the backup.
- Turning the backup copy off stops new copies. Files already in the backup store stay there until a system administrator removes them.

**Why application-level copies** rather than the store's own replication: it works with any S3-compatible backup (another SeaweedFS, a different provider, another site), the copy can be switched on per organization, and the backup has its own keys, so a leaked main-store key cannot delete the backup.

## 4. Not done yet

- Nothing uploads files yet; that comes with the upload pipeline. The building blocks (store, copy, failover) are in place and tested.
- Spreading one store across several servers (SeaweedFS's own replication, for example `-master.defaultReplication=001`) needs extra volume servers that talk to the master over mutually authenticated TLS. That is a later step, for when one server is not enough.
- The bundled backup store runs on the same machine, which is fine for trying it out. For real protection, choose another S3 server on another machine or site under Server settings.
