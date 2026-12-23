-- PostCC fork migration. Fork-owned schema files use versions 9001 and
-- up, so they never collide with upstream OpenPost migrations (0001-8999).
--
-- A collection groups a workspace's media and posts under one name, such as a
-- product, a game, a client or a campaign. Media and posts can belong to
-- several collections. A post also counts as part of every collection that
-- holds one of its media files; that membership is read from the media and is
-- not stored here.
CREATE TABLE content_collections (
    id text PRIMARY KEY,
    workspace_id text NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name text NOT NULL CHECK (btrim(name) <> '' AND char_length(name) <= 80),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
    color text NOT NULL DEFAULT '' CHECK (color = '' OR color ~ '^#[0-9a-f]{6}$'),
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX content_collections_workspace_name_idx
    ON content_collections (workspace_id, lower(name));

CREATE TABLE content_collection_media (
    collection_id text NOT NULL REFERENCES content_collections(id) ON DELETE CASCADE,
    media_id text NOT NULL REFERENCES media_attachments(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (collection_id, media_id)
);

CREATE INDEX content_collection_media_media_idx ON content_collection_media (media_id);

CREATE TABLE content_collection_publications (
    collection_id text NOT NULL REFERENCES content_collections(id) ON DELETE CASCADE,
    publication_id text NOT NULL REFERENCES publications(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (collection_id, publication_id)
);

CREATE INDEX content_collection_publications_publication_idx
    ON content_collection_publications (publication_id);
