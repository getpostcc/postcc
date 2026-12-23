-- PostCC fork migration (see 9001 for the numbering rule).
--
-- What a new organization said about itself after signing up: what it mostly
-- posts and whether one person or a team uses it. Both answers are optional;
-- a row with neither means the questions were skipped and are not asked again.
CREATE TABLE starter_profiles (
    organization_id text PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    content_kind text NOT NULL DEFAULT '' CHECK (content_kind IN ('', 'short_video', 'long_video', 'images_text')),
    team_use text NOT NULL DEFAULT '' CHECK (team_use IN ('', 'solo', 'team')),
    answered_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
