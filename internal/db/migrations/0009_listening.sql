-- Listening: the key service that lets buyers play what they bought, and
-- following artists and other listeners.

-- Each organization's service key for the software key service: an X-Wing
-- (ML-KEM-768 + X25519) key pair whose private seed is sealed with the
-- server's master key. Track keys are wrapped to it by the artist's
-- browser, and rewrapped to each buyer's own public key on purchase.
CREATE TABLE org_service_keys (
    org_id     uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    kem_public bytea NOT NULL CHECK (length(kem_public) = 1216),
    sealed     bytea NOT NULL CHECK (length(sealed) BETWEEN 1 AND 256),
    created_at timestamptz NOT NULL DEFAULT now()
);

-- A listed track's key K, wrapped to the organization's service key by the
-- artist's browser (X-Wing ciphertext, then K sealed with AES-256-GCM).
ALTER TABLE listings ADD COLUMN service_key bytea
    CHECK (service_key IS NULL OR length(service_key) BETWEEN 1 AND 4096);

-- Who follows whom. Both people must be in the same organization; queries
-- check that against their current organization, so a follow never shows
-- across organizations.
CREATE TABLE follows (
    follower_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    followee_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (follower_id, followee_id),
    CHECK (follower_id <> followee_id)
);
CREATE INDEX follows_followee ON follows (followee_id, created_at DESC);

CREATE INDEX library_waiting ON library (file_id) WHERE key_state = 'waiting';
