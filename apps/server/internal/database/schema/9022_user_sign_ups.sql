-- Where an account came from, written once when it is made. source is NULL when
-- it was not recorded and empty when the person came directly. Accounts older
-- than this file have no row.
CREATE TABLE user_sign_ups (
    user_id text PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    surface text NOT NULL CHECK (surface IN ('web', 'ios', 'android')),
    method text NOT NULL,
    source text,
    medium text NOT NULL DEFAULT '',
    campaign text NOT NULL DEFAULT '',
    referrer text NOT NULL DEFAULT '',
    landing_page text NOT NULL DEFAULT '',
    country text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX user_sign_ups_created_at_idx ON user_sign_ups (created_at);

-- What the visitor brought waits here while they are at Google or another
-- sign-in service.
ALTER TABLE oidc_auth_requests ADD COLUMN sign_up_origin text NOT NULL DEFAULT '';
