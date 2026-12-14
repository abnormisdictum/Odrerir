-- Encrypted user folders: each person's keys and the files they upload.
-- Audio is split and encrypted in the browser; the server only ever holds
-- encrypted chunks, public keys and a private-key bundle that is itself
-- encrypted on the device with the person's passphrase.

CREATE TABLE user_keys (
    user_id        uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    kem_public     bytea NOT NULL CHECK (length(kem_public) = 1216),   -- ML-KEM-768 + X25519 (X-Wing)
    mldsa_public   bytea NOT NULL CHECK (length(mldsa_public) = 1952), -- ML-DSA-65
    ed25519_public bytea NOT NULL CHECK (length(ed25519_public) = 32),
    private_bundle bytea NOT NULL CHECK (length(private_bundle) BETWEEN 1 AND 4096),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE files (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    owner_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state        text NOT NULL DEFAULT 'uploading' CHECK (state IN ('uploading', 'ready')),
    chunk_count  int CHECK (chunk_count >= 0),
    manifest     bytea,  -- signed by the owner (ML-DSA-65 and Ed25519)
    sig_mldsa    bytea,
    sig_ed25519  bytea,
    created_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    CHECK ((state = 'ready') = (manifest IS NOT NULL AND sig_mldsa IS NOT NULL AND sig_ed25519 IS NOT NULL))
);
CREATE INDEX files_owner ON files (owner_id, created_at DESC);
CREATE INDEX files_uploading ON files (created_at) WHERE state = 'uploading';

-- What the server stored for each chunk, to check the signed manifest.
CREATE TABLE file_chunks (
    file_id uuid NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    idx     int NOT NULL CHECK (idx >= 0),
    hash    bytea NOT NULL CHECK (length(hash) = 32), -- SHA-256 of the encrypted chunk
    size    int NOT NULL CHECK (size >= 16), -- ciphertext with its 16-byte tag
    PRIMARY KEY (file_id, idx)
);
