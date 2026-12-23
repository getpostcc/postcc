-- PostCC fork migration (see 9001 for the numbering rule).
--
-- A starter task an organization chose to skip. A skipped task gives no
-- reward; removing the row puts the task back. Whether a task is done is never
-- stored: it is read from the organization's posts, accounts and goal, and a
-- reward that was paid is an allowance grant (9002).
CREATE TABLE starter_task_skips (
    organization_id text NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    task_key text NOT NULL CHECK (btrim(task_key) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, task_key)
);
