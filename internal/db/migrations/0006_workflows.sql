-- Roles inside an organization and the upload workflow its admin designs.

-- Roles a member holds besides being an admin (users.role): artist,
-- editor, moderator, listener, bot. A member can hold several.
CREATE TABLE user_roles (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role    text NOT NULL CHECK (role IN ('artist', 'editor', 'moderator', 'listener', 'bot')),
    PRIMARY KEY (user_id, role)
);
INSERT INTO user_roles (user_id, role) SELECT id, 'artist' FROM users WHERE org_id IS NOT NULL;

-- Every saved version of an organization's workflow. Files keep the
-- version they were uploaded under, so editing never strands them.
CREATE TABLE org_workflows (
    org_id     uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    version    int NOT NULL CHECK (version > 0),
    graph      jsonb NOT NULL,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, version)
);

-- Where each file is in its workflow. stage is the step it waits at (or
-- the ending it reached); outcome is set once it reaches an ending.
ALTER TABLE files
    ADD COLUMN workflow_version int,
    ADD COLUMN chunk_size int NOT NULL DEFAULT 65536 CHECK (chunk_size IN (65536, 262144, 1048576)),
    ADD COLUMN max_bytes bigint NOT NULL DEFAULT 68719476736,
    ADD COLUMN keep_hours int NOT NULL DEFAULT 24,
    ADD COLUMN stage text,
    ADD COLUMN outcome text CHECK (outcome IN ('published', 'returned'));
CREATE INDEX files_waiting ON files (org_id, stage) WHERE state = 'ready' AND outcome IS NULL;

-- The people a file's key was shared with when it was uploaded (from the
-- signed manifest), so only they are offered it for review.
CREATE TABLE file_recipients (
    file_id uuid NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (file_id, user_id)
);

-- Review decisions, one per person per step.
CREATE TABLE file_reviews (
    file_id     uuid NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    stage       text NOT NULL,
    reviewer_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    decision    text NOT NULL CHECK (decision IN ('approved', 'rejected')),
    note        text NOT NULL DEFAULT '' CHECK (length(note) <= 2000),
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (file_id, stage, reviewer_id)
);
