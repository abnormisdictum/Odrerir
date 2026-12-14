# Upload workflow and roles

Each organization's admins decide what happens to an upload. They edit the workflow under **Upload workflow** as a flow graph, and they give people roles on the **People** page.

## Roles

Admin access (`users.role`: member or admin) is separate from roles. A person can hold several roles:

| Role | What it does today |
| --- | --- |
| Artist | Uploads music (by default; see [permissions](permissions.md)). |
| Editor | Reviews uploads at review steps done by editors. |
| Moderator | Reviews uploads at review steps done by moderators. |
| Listener | Reserved for listening to published music (store not built yet). |
| Bot | Reserved for automated accounts (not built yet). |

New members start as artists. An admin toggles roles with the chips in the People list.

Who may use which feature (uploading, seeing and rerunning workflow runs) is set per group on the **Permissions** page; see [permissions and workflow runs](permissions.md).

## Steps

| Step | Settings | Notes |
| --- | --- | --- |
| Upload (fixed) | who may upload, accepted formats, largest file | Formats are checked in the uploader's browser by extension; the server cannot see inside files. The size limit is enforced by the server too. |
| Encrypt and split (fixed) | chunk size: 64 KB, 256 KB or 1 MB | Always AES-256-GCM, key wrapped with X-Wing (ML-KEM-768 + X25519). |
| Store (fixed) | hours an unfinished upload is kept (1–168) | Backup copies follow the organization's security policy. |
| Review | editors or moderators, approvals needed (1–5); exits *approved* and *rejected* | One rejection, which needs a note, sends the file down *rejected* at once. |
| Automated check | none yet | Placeholder for bots: lets every file through for now. |
| Published | ending | Ready for listeners. |
| Returned to artist | ending | The artist sees the reviewers' notes. |

The first three steps always come in that order. A workflow is valid only if:

- every exit is connected;
- every step can be reached from the upload;
- there are no loops;
- there is at least one Published ending.

The editor shows problems as you edit, and the server checks again when you save.

## Versions

Each save is a new version (`org_workflows`). Every file records the version it was uploaded under, along with its chunk size, size limit and how long it is kept. Editing the workflow therefore never strands or changes files already in it. An organization that never saved a workflow runs the default: an editor review, then moderation.

A save names the version it was based on. If someone else saved in between, the save is refused.

## Sharing keys with reviewers

The server cannot decrypt uploads, so a review step only works if its reviewers can open the file.

1. When an upload starts, the server lists the organization's active members who hold a role used by any review step and who have an encryption key.
2. The uploader's browser wraps the file key K to each of them.
3. The wrapped keys go into the signed manifest (`recipients`), and the server records who they are.
4. A reviewer's browser checks the manifest's signatures against the uploader's public keys and opens K with its own private key.

Limits of this design:

- **Later reviewers:** someone who becomes a reviewer, or creates a key, after a file was uploaded cannot open that file. Re-sharing will need the artist's browser.
- **Trust in the server's keys:** a reviewer gets the uploader's public keys from the server. A compromised server could therefore show a reviewer a different, validly signed file. It still could not read any file.

## API

- `GET/PUT /api/v1/orgs/{org}/workflow`: the graph, version, options and role counts (org admins).
- `GET /api/v1/me/upload-rules`: what the caller may upload.
- `GET /api/v1/me/files/{id}/runs`: the workflow runs of the caller's file.
- `GET /api/v1/reviews`, `GET /api/v1/reviews/{id}/chunks/{n}`, `POST /api/v1/reviews/{id}`: the review queue.
- Roles are set with `roles` on `POST/PATCH /api/v1/orgs/{org}/users`.
- The workflow is included in organization settings backups (YAML).
