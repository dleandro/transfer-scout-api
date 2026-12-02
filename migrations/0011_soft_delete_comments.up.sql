-- Comments can be deleted by their author (dec_01M8VV4ZP6YCXPYJMP7DZBESSE).
-- A soft delete, consistent with likes and follows: ListComments filters on
-- deleted_at IS NULL, and the row stays for moderation history.
ALTER TABLE comments ADD COLUMN deleted_at TIMESTAMPTZ;

-- The listing query only ever reads live comments, oldest first.
DROP INDEX idx_comments_rumour_id;
CREATE INDEX idx_comments_rumour_id_active ON comments (rumour_id, created_at) WHERE deleted_at IS NULL;
