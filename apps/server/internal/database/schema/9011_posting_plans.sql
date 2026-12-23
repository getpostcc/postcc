-- PostCC fork migration (see 9001 for the numbering rule).
--
-- Posting plans: named weekly posting times a post can be queued into, such
-- as "Short videos daily" or "Long videos weekly". The times of a plan are
-- rows in posting_schedules with its plan_id. Rows without a plan_id stay
-- what they were: the Workspace's own posting schedule, which acts as its
-- default plan, so earlier schedules and the code that writes them keep
-- working unchanged.
--
-- A time with a social_account_id applies to that account only. An account
-- with times of its own in a plan uses those instead of the plan's shared
-- times, so one plan can post TikTok five times a day and YouTube once.
CREATE TABLE posting_plans (
    id character varying PRIMARY KEY,
    workspace_id character varying NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    name character varying NOT NULL CHECK (btrim(name) <> '' AND char_length(name) <= 80),
    position integer NOT NULL DEFAULT 0,
    created_at timestamp with time zone NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamp with time zone NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX posting_plans_workspace_name_key ON posting_plans (workspace_id, lower(name));

ALTER TABLE posting_schedules
    ADD COLUMN plan_id character varying REFERENCES posting_plans (id) ON DELETE CASCADE,
    ADD COLUMN social_account_id character varying REFERENCES social_accounts (id) ON DELETE CASCADE;

CREATE INDEX posting_schedules_plan_id_idx ON posting_schedules (plan_id);
CREATE INDEX posting_schedules_social_account_id_idx ON posting_schedules (social_account_id);
CREATE INDEX posting_schedules_workspace_id_plan_idx ON posting_schedules (workspace_id) WHERE plan_id IS NULL;
