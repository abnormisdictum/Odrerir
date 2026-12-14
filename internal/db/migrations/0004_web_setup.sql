-- Everything is set up in the web interface.

-- Server settings (address, certificate, post-quantum switch, backup store)
-- as one JSON document, sealed with the master key because it can hold a
-- private key and storage credentials.
CREATE TABLE server_settings (
    id         boolean PRIMARY KEY DEFAULT true CHECK (id),
    sealed     bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Certificates the server makes or fetches itself (its self-made
-- certificate, Let's Encrypt certificates and account key), sealed.
CREATE TABLE cert_cache (
    name       text PRIMARY KEY,
    sealed     bytea NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Guided first-run setup: done once per platform, organization and person.
ALTER TABLE system_settings ADD COLUMN setup_done boolean NOT NULL DEFAULT false;
ALTER TABLE organizations ADD COLUMN setup_done boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN setup_done boolean NOT NULL DEFAULT false;

-- Installs that existed before this change are already set up.
UPDATE system_settings SET setup_done = EXISTS (SELECT 1 FROM users WHERE is_sysadmin);
UPDATE organizations SET setup_done = true;
UPDATE users SET setup_done = true WHERE password_hash IS NOT NULL OR sso_subject IS NOT NULL;
