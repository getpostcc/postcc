-- PostCC fork migration (see 9001 for the numbering rule).
--
-- An allowance grant raises one limit of an organization on the free plan:
-- a starter task that was completed, or an adjustment an instance
-- administrator made by hand. Grants add to the free plan's own limits; a paid
-- plan's limits come from its subscription and ignore them. A grant with an
-- expiry stops counting at that moment and stays as a record.
--
-- One source gives one grant per limit: the unique index is what makes a
-- reward impossible to collect twice.
CREATE TABLE allowance_grants (
    id text PRIMARY KEY,
    organization_id text NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    limit_key text NOT NULL CHECK (btrim(limit_key) <> ''),
    amount bigint NOT NULL CHECK (amount > 0),
    source text NOT NULL CHECK (source IN ('task', 'admin')),
    source_key text NOT NULL CHECK (btrim(source_key) <> ''),
    note text NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
    created_by text NOT NULL DEFAULT '',
    expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX allowance_grants_source_idx
    ON allowance_grants (organization_id, source, source_key, limit_key);
