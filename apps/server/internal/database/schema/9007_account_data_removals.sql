-- PostCC fork migration (see 9001 for the numbering rule).
--
-- An account its Workspace removed. Removing an account deletes what was read
-- from it: statistics, comments, messages, imported posts and the cached
-- photo. The row is written with the removal, and the purge runs again for an
-- hour afterwards so a read that was already under way cannot leave anything
-- behind.
CREATE TABLE account_data_removals (
    social_account_id varchar PRIMARY KEY REFERENCES social_accounts(id) ON DELETE CASCADE,
    workspace_id varchar NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    requested_at timestamptz NOT NULL,
    purged_at timestamptz
);
