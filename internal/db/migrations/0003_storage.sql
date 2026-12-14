-- Object storage replication to a separate backup store.

-- An organization admin (or a system admin) can turn it on for one
-- organization; a system admin can require it for all.
ALTER TABLE organizations ADD COLUMN replicate boolean NOT NULL DEFAULT false;
ALTER TABLE system_settings ADD COLUMN replicate_all boolean NOT NULL DEFAULT false;

-- Objects whose backup copy still has to be brought up to date. An empty
-- key means "copy everything" (used when replication is switched on).
CREATE TABLE storage_sync (
    org_id     uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    key        text NOT NULL,
    queued_at  timestamptz NOT NULL DEFAULT now(),
    attempts   int NOT NULL DEFAULT 0,
    next_at    timestamptz NOT NULL DEFAULT now(),
    last_error text NOT NULL DEFAULT '',
    PRIMARY KEY (org_id, key)
);
