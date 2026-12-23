-- PostCC fork migration (see 9001 for the numbering rule).
--
-- Quick replies: answers a Workspace gives often, saved once and put into the
-- reply box of a comment or a message in one press. Putting one in copies its
-- text, so editing or deleting a saved reply never changes a reply already
-- written or sent.
CREATE TABLE saved_replies (
    id character varying PRIMARY KEY,
    workspace_id character varying NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    title character varying NOT NULL CHECK (btrim(title) <> '' AND char_length(title) <= 60),
    body text NOT NULL CHECK (btrim(body) <> '' AND char_length(body) <= 2000),
    created_at timestamp with time zone NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamp with time zone NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX saved_replies_workspace_title_key ON saved_replies (workspace_id, lower(title));
