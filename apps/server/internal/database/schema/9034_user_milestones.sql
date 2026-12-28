-- PostCC fork migration (see 9001 for the numbering rule).
--
-- How far a person has come: signed up, connected a first account, wrote a
-- first post, started a trial, had a first post published. One row per person
-- and step with the time and the client, nothing about the account or the post.
-- A step that finishes later, in a job, has its row and client from the moment
-- the person asked for it; reached_at is empty until then.
CREATE TABLE user_milestones (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    step text NOT NULL
        CHECK (step IN ('signed_up', 'connected_account', 'wrote_post', 'started_trial', 'published')),
    client text NOT NULL CHECK (client IN ('web', 'ios', 'android', 'other')),
    app_version text NOT NULL DEFAULT '',
    reached_at timestamp with time zone,
    PRIMARY KEY (user_id, step)
);

CREATE INDEX user_milestones_signed_up_idx ON user_milestones (reached_at) WHERE step = 'signed_up';
