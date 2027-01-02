-- The title as the event's first article had it. title_norm is the normalized form.
ALTER TABLE event ADD COLUMN title TEXT NOT NULL DEFAULT '';
