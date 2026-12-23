-- PostCC fork migration (see 9001 for the numbering rule).
--
-- Keeps one person from collecting the free plan more than once.
--
-- email_identity names the mailbox an address delivers to, so two spellings
-- of one mailbox count as one person at sign-up: letter case, a "+tag" before
-- the @, and for Gmail the dots and the googlemail.com spelling. It is the
-- only definition of that rule; Go asks the database rather than repeating it.
CREATE FUNCTION email_identity(address text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT CASE
        WHEN parts.domain IS NULL OR parts.mailbox IS NULL THEN parts.whole
        WHEN parts.domain IN ('gmail.com', 'googlemail.com') THEN
            COALESCE(NULLIF(replace(split_part(parts.mailbox, '+', 1), '.', ''), ''), parts.mailbox) || '@gmail.com'
        ELSE COALESCE(NULLIF(split_part(parts.mailbox, '+', 1), ''), parts.mailbox) || '@' || parts.domain
    END
    FROM (
        SELECT
            trimmed.whole,
            NULLIF(substring(trimmed.whole from '^(.*)@[^@]*$'), '') AS mailbox,
            NULLIF(substring(trimmed.whole from '@([^@]*)$'), '') AS domain
        FROM (SELECT lower(btrim(address)) AS whole) trimmed
    ) parts
$$;

CREATE INDEX users_email_identity_idx ON users (email_identity(email));

-- What a person earned and used on the free plan, kept after they delete
-- their account so that registering again with the same mailbox does not pay
-- the rewards again. mailbox_key is a keyed one-way hash of email_identity;
-- the address itself is not kept. Rows move back to the person when they
-- create an organization again, and are removed after twelve months (grants)
-- or when their month is over (usage).
CREATE TABLE departed_allowance_grants (
    mailbox_key text NOT NULL CHECK (btrim(mailbox_key) <> ''),
    limit_key text NOT NULL CHECK (btrim(limit_key) <> ''),
    amount bigint NOT NULL CHECK (amount > 0),
    source text NOT NULL CHECK (source IN ('task', 'admin')),
    source_key text NOT NULL CHECK (btrim(source_key) <> ''),
    note text NOT NULL DEFAULT '',
    created_by text NOT NULL DEFAULT '',
    expires_at timestamptz,
    created_at timestamptz NOT NULL,
    kept_at timestamptz NOT NULL,
    PRIMARY KEY (mailbox_key, source, source_key, limit_key)
);

CREATE INDEX departed_allowance_grants_kept_at_idx ON departed_allowance_grants (kept_at);

CREATE TABLE departed_usage (
    mailbox_key text NOT NULL CHECK (btrim(mailbox_key) <> ''),
    metric text NOT NULL CHECK (btrim(metric) <> ''),
    period_start timestamptz NOT NULL,
    value bigint NOT NULL CHECK (value > 0),
    PRIMARY KEY (mailbox_key, metric, period_start)
);
