-- PostCC fork migration (see 9001 for the numbering rule).
--
-- When a planned destination began to wait for its account to be reconnected.
-- It waits for up to seven days (services/reconnectwait) and is empty again
-- once the account works. The admin console counts these.
ALTER TABLE renditions ADD COLUMN reconnect_wait_at timestamptz;

-- Since when its author is asked whether it should still go out: the account
-- works again, but the planned time is more than a day ago. A destination
-- never has both.
ALTER TABLE renditions ADD COLUMN reconnect_ask_at timestamptz;

CREATE INDEX renditions_reconnect_wait_idx ON renditions (social_account_id) WHERE reconnect_wait_at IS NOT NULL;
CREATE INDEX renditions_reconnect_ask_idx ON renditions (social_account_id) WHERE reconnect_ask_at IS NOT NULL;
