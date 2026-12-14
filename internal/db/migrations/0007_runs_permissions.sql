-- Which features each group (role) may use, chosen by the organization's
-- admins. NULL means the defaults.
ALTER TABLE organizations ADD COLUMN permissions jsonb;

-- A trace of every workflow run: one per upload, plus one per rerun. Runs
-- outlive their files, so admins can still see why something failed.
CREATE TABLE workflow_runs (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    file_id          uuid REFERENCES files(id) ON DELETE SET NULL,
    owner_id         uuid REFERENCES users(id) ON DELETE SET NULL,
    owner_name       text NOT NULL DEFAULT '',
    workflow_version int NOT NULL,
    attempt          int NOT NULL DEFAULT 1 CHECK (attempt > 0),
    rerun_of         uuid REFERENCES workflow_runs(id) ON DELETE SET NULL,
    started_by       uuid REFERENCES users(id) ON DELETE SET NULL,
    status           text NOT NULL DEFAULT 'running'
                     CHECK (status IN ('running', 'waiting', 'published', 'returned', 'failed')),
    stage            text NOT NULL DEFAULT '',  -- the step it is at, or ended at
    stored_bytes     bigint NOT NULL DEFAULT 0,
    started_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz
);
CREATE INDEX workflow_runs_org ON workflow_runs (org_id, started_at DESC);
CREATE INDEX workflow_runs_file ON workflow_runs (file_id, attempt DESC);
CREATE INDEX workflow_runs_active ON workflow_runs (file_id) WHERE status IN ('running', 'waiting');

-- Each step of a run, in order, with its result and why.
CREATE TABLE run_steps (
    run_id      uuid NOT NULL REFERENCES workflow_runs(id) ON DELETE CASCADE,
    seq         int NOT NULL,
    node_id     text NOT NULL,
    node_type   text NOT NULL,
    node_name   text NOT NULL,
    status      text NOT NULL CHECK (status IN ('running', 'waiting', 'passed', 'failed')),
    reason      text NOT NULL DEFAULT '' CHECK (length(reason) <= 4000),
    actor_id    uuid REFERENCES users(id) ON DELETE SET NULL,
    actor_name  text NOT NULL DEFAULT '',
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    PRIMARY KEY (run_id, seq)
);

-- An organization's own groups (besides the built-in roles), for
-- permissions. A person can be in several.
CREATE TABLE org_groups (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    description text NOT NULL DEFAULT '' CHECK (length(description) <= 300),
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (org_id, name)
);

CREATE TABLE group_members (
    group_id uuid NOT NULL REFERENCES org_groups(id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_members_user ON group_members (user_id);
