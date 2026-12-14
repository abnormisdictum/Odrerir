-- Store, payments and bookkeeping.
--
-- Money is always a whole number of the currency's minor unit (cents),
-- with an ISO 4217 code beside it. Card and bank details never reach
-- Odrerir: listeners pay on the payment provider's own page.

-- An organization's store settings (currency, platform fee, providers).
-- NULL means the defaults: no currency yet, so the store is closed.
ALTER TABLE organizations ADD COLUMN billing jsonb;

-- An artist's own account with a payment provider. The settings they
-- typed (API keys) are sealed with the server's key.
CREATE TABLE payment_accounts (
    id          uuid PRIMARY KEY,
    org_id      uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    owner_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider    text NOT NULL CHECK (length(provider) BETWEEN 1 AND 40),
    label       text NOT NULL CHECK (length(label) BETWEEN 1 AND 80),
    live        boolean NOT NULL,           -- takes real money
    public      jsonb NOT NULL DEFAULT '{}', -- the settings that are not secret
    sealed      bytea NOT NULL,             -- every setting, sealed
    disabled    boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX payment_accounts_owner ON payment_accounts (owner_id);

-- A published track an artist offers for sale. The title is public shop
-- text: the music and its own metadata stay encrypted.
CREATE TABLE listings (
    file_id     uuid PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    org_id      uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    artist_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title       text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    currency    char(3) NOT NULL,
    price       bigint NOT NULL CHECK (price > 0 AND price <= 1000000000000),
    account_id  uuid NOT NULL REFERENCES payment_accounts(id) ON DELETE RESTRICT,
    on_sale     boolean NOT NULL DEFAULT true,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX listings_org ON listings (org_id, updated_at DESC) WHERE on_sale;

-- A listener's purchase of one track. The price, fee and fee rule are
-- copied in, so later changes never change a past sale.
CREATE TABLE orders (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    listener_id   uuid REFERENCES users(id) ON DELETE SET NULL,
    listener_name text NOT NULL DEFAULT '',
    artist_id     uuid REFERENCES users(id) ON DELETE SET NULL,
    artist_name   text NOT NULL DEFAULT '',
    file_id       uuid REFERENCES files(id) ON DELETE SET NULL,
    title         text NOT NULL,
    currency      char(3) NOT NULL,
    price         bigint NOT NULL CHECK (price > 0),
    fee           bigint NOT NULL CHECK (fee >= 0),
    total         bigint NOT NULL CHECK (total = price + fee),
    fee_rule      jsonb NOT NULL,
    account_id    uuid REFERENCES payment_accounts(id) ON DELETE SET NULL,
    provider      text NOT NULL,
    live          boolean NOT NULL,
    provider_ref  text,      -- the provider's checkout id
    payment_ref   text,      -- the provider's payment id (for refunds)
    status        text NOT NULL DEFAULT 'starting'
                  CHECK (status IN ('starting', 'pending', 'paid', 'failed', 'refunding', 'refunded', 'attention')),
    problem       text NOT NULL DEFAULT '' CHECK (length(problem) <= 500),
    created_at    timestamptz NOT NULL DEFAULT now(),
    checked_at    timestamptz,
    paid_at       timestamptz,
    refunded_at   timestamptz,
    refunded_by   uuid REFERENCES users(id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX orders_provider_ref ON orders (account_id, provider_ref) WHERE provider_ref IS NOT NULL;
CREATE UNIQUE INDEX orders_one_sale ON orders (listener_id, file_id) WHERE status = 'paid';
CREATE INDEX orders_org ON orders (org_id, created_at DESC);
CREATE INDEX orders_listener ON orders (listener_id, created_at DESC);
CREATE INDEX orders_artist ON orders (artist_id, created_at DESC);
CREATE INDEX orders_pending ON orders (created_at) WHERE status = 'pending';

-- Payments of the built-in test provider (no real money).
CREATE TABLE test_payments (
    order_id  uuid PRIMARY KEY REFERENCES orders(id) ON DELETE CASCADE,
    currency  char(3) NOT NULL,
    amount    bigint NOT NULL,
    status    text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'paid', 'declined', 'refunded'))
);

-- What a listener has bought. key_state says whether the track key has
-- been wrapped to the listener's public key yet (by the key service).
CREATE TABLE library (
    listener_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    file_id     uuid NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    org_id      uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    order_id    uuid NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    key_state   text NOT NULL DEFAULT 'waiting' CHECK (key_state IN ('waiting', 'ready')),
    wrapped_key bytea CHECK (wrapped_key IS NULL OR length(wrapped_key) <= 4096),
    granted_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (listener_id, file_id)
);

-- Double-entry books, one set per organization, per currency, kept apart
-- for test payments (live = false).
CREATE TABLE ledger_accounts (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    code       text NOT NULL CHECK (code IN ('1000', '1100', '1200', '2000', '4000')),
    party_id   uuid,             -- the artist, for per-artist accounts (kept if the account goes)
    party_name text NOT NULL DEFAULT '',
    currency   char(3) NOT NULL,
    live       boolean NOT NULL,
    UNIQUE NULLS NOT DISTINCT (org_id, code, party_id, currency, live)
);

-- Each organization's last entry, locked while posting so entries get
-- consecutive numbers and each one hashes the one before.
CREATE TABLE ledger_heads (
    org_id uuid PRIMARY KEY REFERENCES organizations(id) ON DELETE RESTRICT,
    seq    bigint NOT NULL,
    hash   bytea NOT NULL
);

CREATE TABLE journal_entries (
    id         uuid PRIMARY KEY,
    org_id     uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    seq        bigint NOT NULL CHECK (seq > 0),
    kind       text NOT NULL CHECK (kind IN ('sale', 'collected', 'fee_payment', 'reversal')),
    memo       text NOT NULL DEFAULT '' CHECK (length(memo) <= 500),
    currency   char(3) NOT NULL,
    live       boolean NOT NULL,
    order_id   uuid REFERENCES orders(id) ON DELETE RESTRICT,
    reverses   uuid REFERENCES journal_entries(id) ON DELETE RESTRICT,
    posted_by  uuid,
    posted_at  timestamptz NOT NULL,
    prev_hash  bytea NOT NULL,
    hash       bytea NOT NULL CHECK (length(hash) = 32),
    UNIQUE (org_id, seq)
);
CREATE INDEX journal_entries_order ON journal_entries (order_id);
CREATE UNIQUE INDEX journal_entries_reversed_once ON journal_entries (reverses) WHERE reverses IS NOT NULL;

CREATE TABLE journal_lines (
    entry_id   uuid NOT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    line       int NOT NULL CHECK (line > 0),
    account_id uuid NOT NULL REFERENCES ledger_accounts(id) ON DELETE RESTRICT,
    debit      bigint NOT NULL DEFAULT 0,
    credit     bigint NOT NULL DEFAULT 0,
    CHECK ((debit > 0 AND credit = 0) OR (credit > 0 AND debit = 0)),
    PRIMARY KEY (entry_id, line)
);
CREATE INDEX journal_lines_account ON journal_lines (account_id);

-- The books are append-only: no entry or line is ever changed or removed.
CREATE FUNCTION ledger_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'the ledger is append-only: post a reversing entry instead';
END $$;
CREATE TRIGGER journal_entries_append_only BEFORE UPDATE OR DELETE ON journal_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_append_only();
CREATE TRIGGER journal_lines_append_only BEFORE UPDATE OR DELETE ON journal_lines
    FOR EACH ROW EXECUTE FUNCTION ledger_append_only();

-- Every entry balances, in its own currency and books, when the
-- transaction that posts it commits.
CREATE FUNCTION ledger_entry_balances() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    e journal_entries%ROWTYPE;
    dr bigint; cr bigint; n int; wrong int;
BEGIN
    SELECT * INTO e FROM journal_entries WHERE id = NEW.entry_id;
    SELECT coalesce(sum(l.debit), 0), coalesce(sum(l.credit), 0), count(*),
           count(*) FILTER (WHERE a.org_id <> e.org_id OR a.currency <> e.currency OR a.live <> e.live)
      INTO dr, cr, n, wrong
      FROM journal_lines l JOIN ledger_accounts a ON a.id = l.account_id
     WHERE l.entry_id = NEW.entry_id;
    IF n < 2 OR dr <> cr OR wrong > 0 THEN
        RAISE EXCEPTION 'journal entry % does not balance', NEW.entry_id;
    END IF;
    RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER journal_lines_balance AFTER INSERT ON journal_lines
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION ledger_entry_balances();
