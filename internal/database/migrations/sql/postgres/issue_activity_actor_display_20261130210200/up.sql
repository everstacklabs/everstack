-- The actor's name or email captured when an activity row is written, so a
-- teammate's change reads as who made it. Rows written before this column
-- keep '' and display as "A teammate".
ALTER TABLE issue_activity ADD COLUMN IF NOT EXISTS actor_display TEXT NOT NULL DEFAULT '';
