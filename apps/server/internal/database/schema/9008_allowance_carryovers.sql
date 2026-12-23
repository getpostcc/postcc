-- PostCC fork migration (see 9001 for the numbering rule).
--
-- What a person earned and used on the free plan follows the person when
-- their organization is deleted. Without it, deleting an organization and
-- creating another would pay every starter reward again and start the month's
-- allowance from zero.
--
-- Rows are written when an organization is deleted and move into the next
-- organization the person creates. They hold numbers only, no content, and go
-- with the user's account.
CREATE TABLE carried_allowance_grants (
    user_id varchar NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    limit_key text NOT NULL CHECK (btrim(limit_key) <> ''),
    amount bigint NOT NULL CHECK (amount > 0),
    source text NOT NULL CHECK (source IN ('task', 'admin')),
    source_key text NOT NULL CHECK (btrim(source_key) <> ''),
    note text NOT NULL DEFAULT '',
    created_by text NOT NULL DEFAULT '',
    expires_at timestamptz,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, source, source_key, limit_key)
);

CREATE TABLE carried_usage (
    user_id varchar NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    metric text NOT NULL CHECK (btrim(metric) <> ''),
    period_start timestamptz NOT NULL,
    value bigint NOT NULL CHECK (value > 0),
    PRIMARY KEY (user_id, metric, period_start)
);
