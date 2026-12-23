-- PostCC fork migration (see 9001 for the numbering rule).
--
-- A reminder a Workspace was already sent for a period: the month's posts
-- running low or used up, or a week with nothing planned. The hourly sweep
-- writes the row before it notifies anyone, so each is told once whatever
-- happens to the notification rows and email jobs afterwards.
CREATE TABLE workspace_nudges (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (btrim(kind) <> ''),
    period text NOT NULL CHECK (btrim(period) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, kind, period)
);
