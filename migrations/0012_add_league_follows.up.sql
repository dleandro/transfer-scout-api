-- League follows: a user can follow a whole league, and the Following feed
-- then includes every rumour touching a club in it. Its own table rather
-- than a nullable league_id on follows: club follows stay exactly as they
-- are, and neither table needs an "exactly one of" CHECK. Same soft-delete
-- and re-follow-restores-the-row shape as follows (0007).
CREATE TABLE league_follows (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    league_id   UUID NOT NULL REFERENCES leagues (id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at  TIMESTAMPTZ,
    UNIQUE (user_id, league_id)
);
CREATE INDEX idx_league_follows_user_id_active ON league_follows (user_id) WHERE deleted_at IS NULL;
