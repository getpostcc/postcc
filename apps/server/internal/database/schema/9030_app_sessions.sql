-- PostCC fork migration (see 9001 for the numbering rule).
--
-- Phone app sessions. A session remembers which client signed in. The app
-- exchanges its credential for a new one each time it opens, and the session
-- keeps its ID: credential_version names the one credential that still works.
-- The replaced credential can only be exchanged again, for the same new one,
-- until previous_credential_until, because the phone may have lost the answer.
-- renewal_nonce_hash is the SHA-256 of a random value the phone chose for that
-- exchange: whoever repeats it has to know the value, so a stolen credential
-- does not lead to the new one.
-- Browser sessions stay at version 0 and are never exchanged.
ALTER TABLE user_sessions
    ADD COLUMN client text NOT NULL DEFAULT 'web' CHECK (client IN ('web', 'ios', 'android')),
    ADD COLUMN app_version text NOT NULL DEFAULT '',
    ADD COLUMN credential_version integer NOT NULL DEFAULT 0,
    ADD COLUMN credential_issued_at timestamp with time zone,
    ADD COLUMN previous_credential_until timestamp with time zone,
    ADD COLUMN renewal_nonce_hash text NOT NULL DEFAULT '';
