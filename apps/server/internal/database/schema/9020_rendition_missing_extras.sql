-- PostCC fork migration (see 9001 for the numbering rule; 9017 to 9020 are left
-- to work that is under way beside this).
--
-- What a platform did not take although the post itself is out: a cover, a
-- caption file, a playlist entry. NULL when nothing is missing. An object also
-- holds what is needed to add it later, so adding never reads the post again.
ALTER TABLE renditions ADD COLUMN missing_extras jsonb;
