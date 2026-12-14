-- Odrerir platform foundation: tenants, accounts, sessions, policies, audit.
-- IDs are random UUIDs so they cannot be guessed or enumerated.

CREATE TABLE system_settings (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    require_mfa boolean NOT NULL DEFAULT false,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO system_settings DEFAULT VALUES;

-- A tenant.
CREATE TABLE organizations (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,62}$'),
    name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    require_mfa boolean NOT NULL DEFAULT false,
    require_sso boolean NOT NULL DEFAULT false,
    disabled    boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- One OpenID Connect identity provider per organization.
CREATE TABLE sso_providers (
    org_id            uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    issuer            text NOT NULL CHECK (issuer ~ '^https://'),
    client_id         text NOT NULL CHECK (length(client_id) BETWEEN 1 AND 500),
    client_secret_enc bytea NOT NULL,          -- sealed with the master key
    enabled           boolean NOT NULL DEFAULT false,
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          uuid REFERENCES organizations(id) ON DELETE CASCADE,
    role            text NOT NULL CHECK (role IN ('sysadmin', 'org_admin', 'user')),
    email           text NOT NULL CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 254),
    name            text NOT NULL DEFAULT '' CHECK (length(name) <= 200),
    password_hash   text,                       -- Argon2id; NULL until set
    totp_secret_enc bytea,                      -- sealed with the master key
    totp_pending_enc bytea,                     -- during enrolment, until confirmed
    totp_last_step  bigint NOT NULL DEFAULT 0,  -- blocks code reuse
    sso_subject     text,                       -- the IdP's stable user id
    theme           text NOT NULL DEFAULT 'system' CHECK (theme IN ('system', 'light', 'dark')),
    accent          text NOT NULL DEFAULT 'mead' CHECK (accent ~ '^[a-z]{1,20}$'),
    disabled        boolean NOT NULL DEFAULT false,
    failed_logins   int NOT NULL DEFAULT 0,
    locked_until    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    -- System administrators belong to no organization; everyone else to one.
    CHECK ((role = 'sysadmin') = (org_id IS NULL))
);
CREATE UNIQUE INDEX users_email_key ON users (email);
CREATE UNIQUE INDEX users_sso_key ON users (org_id, sso_subject) WHERE sso_subject IS NOT NULL;
CREATE INDEX users_org_idx ON users (org_id);

CREATE TABLE recovery_codes (
    user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash bytea NOT NULL,
    PRIMARY KEY (user_id, code_hash)
);

-- stage: 'mfa' waits for a second factor, 'enroll' must set up 2FA,
-- 'full' is signed in. Only a hash of the cookie token is stored.
CREATE TABLE sessions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash   bytea NOT NULL UNIQUE,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    stage        text NOT NULL CHECK (stage IN ('mfa', 'enroll', 'full')),
    via_sso      boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    ip           text NOT NULL DEFAULT '',
    user_agent   text NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user_idx ON sessions (user_id);

-- One-time links to set a password (new accounts and resets).
CREATE TABLE setup_tokens (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

-- In-flight SSO sign-ins (state, nonce and PKCE verifier).
CREATE TABLE sso_states (
    state_hash bytea PRIMARY KEY,
    org_id     uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    nonce      text NOT NULL,
    verifier   text NOT NULL,
    expires_at timestamptz NOT NULL
);

-- Append-only for the server role (see db.Migrate).
CREATE TABLE audit_log (
    id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at       timestamptz NOT NULL DEFAULT now(),
    org_id   uuid,
    actor_id uuid,
    action   text NOT NULL,
    target   text NOT NULL DEFAULT '',
    ip       text NOT NULL DEFAULT ''
);
CREATE INDEX audit_org_idx ON audit_log (org_id, id DESC);
