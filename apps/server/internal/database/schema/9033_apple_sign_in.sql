-- PostCC fork migration (see 9001 for the numbering rule).
--
-- provided_for was added to this file on 2026-12-28, before any release had it.
-- A local or preview database that ran the file earlier lacks the column and
-- has to be created again.
--
-- Sign in with Apple. Apple hands over a person's name once, in the form that
-- brings the browser back, and never in its tokens. The request keeps the name
-- until the browser arrives with the cookie that belongs to it. provided_for is
-- the hash of the person's identifier at Apple: the name is still known when
-- the same person signs up a moment later, until the request is cleaned up.
ALTER TABLE oidc_auth_requests
    ADD COLUMN provided_name text NOT NULL DEFAULT '',
    ADD COLUMN provided_for text NOT NULL DEFAULT '';

-- Apple has to be told when somebody deletes their account or unlinks Apple,
-- and that takes a refresh token of the client they signed in with: the app on
-- an iPhone and the web are two clients. Whatever removes the linked sign-in
-- empties identity_id, so a row without one is a goodbye Apple has not heard
-- yet. subject withdraws it when the same person comes back first.
CREATE TABLE apple_authorizations (
    id text PRIMARY KEY,
    identity_id text REFERENCES user_identities(id) ON DELETE SET NULL,
    subject text NOT NULL,
    client_id text NOT NULL,
    refresh_token_encrypted bytea NOT NULL,
    revoke_attempts integer NOT NULL DEFAULT 0,
    revoke_after timestamp with time zone NOT NULL DEFAULT now(),
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    UNIQUE (identity_id, client_id)
);

CREATE INDEX apple_authorizations_departed_idx ON apple_authorizations (revoke_after) WHERE identity_id IS NULL;
