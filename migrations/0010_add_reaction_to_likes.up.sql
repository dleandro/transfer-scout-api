-- Likes become reactions (owner decision 2026-12-01, api #47): a user's one
-- row per rumour now carries either a like or a dislike, so switching is an
-- update of the same row rather than a second row. Existing rows were all
-- likes, which the default records.
--
-- A CHECK constraint rather than a Postgres ENUM like rumour_status: two
-- values that are unlikely to grow do not need a type of their own.
ALTER TABLE likes
    ADD COLUMN reaction TEXT NOT NULL DEFAULT 'like'
    CHECK (reaction IN ('like', 'dislike'));
