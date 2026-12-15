-- Wrong passwords are counted per account AND per visitor (an address, or
-- an IPv6 /64), so a stranger who knows someone's email address can no
-- longer lock that person out: only the stranger's own address is locked.
CREATE TABLE login_failures (
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    source       text NOT NULL CHECK (length(source) BETWEEN 1 AND 64),
    failures     int NOT NULL DEFAULT 0,
    locked_until timestamptz,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, source)
);

ALTER TABLE users DROP COLUMN failed_logins, DROP COLUMN locked_until;
