-- PostCC fork migration (see 9001 for the numbering rule).
--
-- The language a person uses the app in, so that email reaches them in it.
-- The web app keeps its language in the browser; this is the server's copy,
-- taken from the request that signs someone up and sent by the app when the
-- language is chosen.
CREATE TABLE user_languages (
    user_id varchar PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    language text NOT NULL CHECK (btrim(language) <> ''),
    updated_at timestamptz NOT NULL
);
