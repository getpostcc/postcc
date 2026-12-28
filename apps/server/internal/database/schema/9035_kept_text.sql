-- PostCC fork migration (see 9001 for the numbering rule).
--
-- Marks the text an account keeps of a shared part that was taken out of the
-- post. publication_segment_id then only says where the row stands: below that
-- part, or above the first one. The row takes nothing from it, neither its poll
-- nor its link card.
--
-- IF NOT EXISTS: going back to the version before this one takes the record of
-- this file out of schema_versions and leaves the column with its marks.
ALTER TABLE rendition_segments ADD COLUMN IF NOT EXISTS part_removed boolean NOT NULL DEFAULT false;
