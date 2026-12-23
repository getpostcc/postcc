-- PostCC fork migration (see 9001 for the numbering rule).
--
-- The time zone of the market a Workspace posts for. The publishing page shows
-- each scheduled time in it beside the Workspace's own time. Empty when unset.
ALTER TABLE workspaces ADD COLUMN target_timezone text NOT NULL DEFAULT '';
