-- PostCC fork migration (see 9001 for the numbering rule).
--
-- The phones that get a person's notifications as pushes. A phone belongs to
-- the session it signed in with. device_id is the app's own name for the phone
-- and only means something for its owner. token is Firebase's address of the
-- app on that phone: whoever holds it can address the phone, so it is stored
-- encrypted, and token_hash finds the phone again when another account signs
-- in on it.
CREATE TABLE push_devices (
    id text PRIMARY KEY,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    session_id text NOT NULL UNIQUE REFERENCES user_sessions(id) ON DELETE CASCADE,
    device_id text NOT NULL CHECK (btrim(device_id) <> '' AND char_length(device_id) <= 128),
    platform text NOT NULL CHECK (platform IN ('ios', 'android')),
    token_encrypted bytea NOT NULL,
    token_hash text NOT NULL UNIQUE,
    app_version text NOT NULL DEFAULT '',
    language text NOT NULL DEFAULT '',
    timezone text NOT NULL DEFAULT '',
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    UNIQUE (user_id, device_id)
);

-- Sessions end in many places: signing out, the device list, a new password, a
-- new email address, the identity provider. All of them set revoked_at, and
-- the phone stops getting pushes with the same write.
CREATE FUNCTION push_forget_ended_session() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM push_devices WHERE session_id = NEW.id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER push_session_ended AFTER UPDATE OF revoked_at ON user_sessions
    FOR EACH ROW WHEN (OLD.revoked_at IS NULL AND NEW.revoked_at IS NOT NULL)
    EXECUTE FUNCTION push_forget_ended_session();

-- Comments, mentions and reviews waiting to be told in one push. A workspace
-- sends one such push at most every 15 minutes, so the last sent_at says when
-- the next may go. Told rows are kept for a while: the same comment can arrive
-- twice, from a webhook and from a sync.
CREATE TABLE push_engagement (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    event_id text NOT NULL,
    engagement_id text NOT NULL,
    publication_id text NOT NULL DEFAULT '',
    activity_kind text NOT NULL DEFAULT 'comment',
    provider text NOT NULL DEFAULT '',
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    sent_at timestamp with time zone,
    PRIMARY KEY (user_id, event_id)
);

CREATE INDEX push_engagement_workspace_idx ON push_engagement (user_id, workspace_id, sent_at);
