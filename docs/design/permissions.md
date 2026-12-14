# Permissions and workflow runs

## Groups

A member's groups are their roles (artist, editor, moderator, listener, bot) plus any of the organization's **own groups**, such as "Interns" or "Label partners". Org admins create, rename and delete own groups on the **Permissions** page, and put people in them with the dashed chips on the **People** page.

## Permissions: least privilege

For each feature, each group **allows** it, **denies** it or has **no say**. A person may use a feature only when at least one of their groups allows it and **none denies it**: a deny anywhere wins. So a moderator who is also in a group that denies rerunning cannot rerun, even though moderators may.

Admins of the organization may always use every feature, since they can change the rules anyway.

| Feature | Default |
| --- | --- |
| Upload music | Artists allow |
| See workflow runs | Editors and moderators allow |
| Rerun workflows | Moderators allow |
| Listen to published music | Listeners allow (takes effect with playback) |
| Buy music | Listeners allow |
| Sell music | Artists allow |
| Sales and books | Nobody (admins only), until a group is allowed: for example an "Accountants" group |

The server checks every request against these rules; a member without a feature gets "not found" from its endpoints, and the page hides it.

### Why something is denied

On the People page, **Manage → What they may use** lists every feature for that person. Under each feature they can't use is a line saying where it is restricted: the group that denies it, or that none of their groups allows it, and where to change that. Only admins, who manage members, can see these lines (`GET /orgs/{org}/users/{id}/access` is admin-only).

## Workflow runs

Every upload starts a **run** (`workflow_runs`) that records each step it passes through (`run_steps`): passed, failed, waiting or running, with a reason in plain words and who acted. Runs are kept when a file is deleted (the file id is cleared).

- **Workflow runs** page: every run of the organization, filtered by status, for people with "See workflow runs".
- **My files → History**: an artist's own runs.

### Rerunning

Once the problem is fixed (for example, someone was given the editor role), a person with "Rerun workflows" can rerun a failed or returned run:

- **From the failed step**: same workflow version, starting at the review or check step where it stopped.
- **From the start**: with the organization's current workflow. Upload, encryption and storage are carried over, because the file is already stored.

A rerun is a new attempt; the old one stays in the history. Only the latest attempt of a file can be rerun.

A run that failed while uploading, encrypting or storing, or whose file was deleted, is marked **Needs a new upload**: only the artist can fix it, by uploading the file again, so it can't be rerun.

## API

- `GET/PUT /api/v1/orgs/{org}/permissions` (admins): grants, features, groups with member counts, defaults.
- `POST /api/v1/orgs/{org}/groups`, `PATCH/DELETE /api/v1/orgs/{org}/groups/{id}` (admins).
- `PATCH /api/v1/orgs/{org}/users/{id}` with `groups`: a member's own groups.
- `GET /api/v1/orgs/{org}/users/{id}/access` (admins): what a member may use, and why not.
- `GET /api/v1/orgs/{org}/runs?status=` (See workflow runs), `POST /api/v1/orgs/{org}/runs/{id}/rerun` with `{"from":"step"|"start"}` (Rerun workflows).
- Permissions are included in organization settings backups (YAML). Own groups are not yet.
