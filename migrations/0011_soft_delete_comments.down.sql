-- Going down hard-deletes soft-deleted comments: without deleted_at they
-- would reappear in every listing.
DELETE FROM comments WHERE deleted_at IS NOT NULL;
DROP INDEX idx_comments_rumour_id_active;
CREATE INDEX idx_comments_rumour_id ON comments (rumour_id, created_at);
ALTER TABLE comments DROP COLUMN deleted_at;
