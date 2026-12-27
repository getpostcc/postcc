-- PostCC fork migration (see 9001 for the numbering rule).
--
-- A phone app gets the result of a browser sign-in through an address of its
-- own scheme, and another app can register the same scheme. The app therefore
-- sends only the SHA-256 challenge of a random value when it starts, and shows
-- the value itself to exchange the one-time code (RFC 7636). The code alone
-- signs nobody in.
--
-- A login handoff holds no session: the session starts when the app exchanges
-- the code. Unfinished handoffs from before carry no challenge and are refused.
ALTER TABLE oidc_auth_requests
    ADD COLUMN app_challenge text NOT NULL DEFAULT '';

ALTER TABLE oidc_native_handoffs
    ADD COLUMN app_challenge text NOT NULL DEFAULT '',
    ALTER COLUMN session_id DROP NOT NULL;
