-- PostCC fork migration (see 9001 for the numbering rule).
--
-- A Workspace's publishing rhythm: how many posts it means to send each week,
-- and the weeks it asked its streak to wait. The streak itself is never
-- stored; it is counted from the posts that went out.
CREATE TABLE workspace_weekly_goals (
    workspace_id text PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    posts integer NOT NULL CHECK (posts BETWEEN 1 AND 50),
    updated_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- One row per paused week, named by a day inside that week in the Workspace's
-- time zone. A week with a row neither breaks the streak nor adds to it.
CREATE TABLE workspace_streak_pauses (
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    week_start date NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, week_start)
);
