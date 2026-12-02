package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// Reaction is the value stored in likes.reaction. A user has at most one
// active reaction per rumour, so liking a disliked rumour switches it.
type Reaction string

const (
	ReactionLike    Reaction = "like"
	ReactionDislike Reaction = "dislike"
)

// LikeRumour records userID's like of rumourID. See react.
func (s *Store) LikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error {
	return s.react(ctx, rumourID, userID, ReactionLike)
}

// DislikeRumour records userID's dislike of rumourID. See react.
func (s *Store) DislikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error {
	return s.react(ctx, rumourID, userID, ReactionDislike)
}

// UnlikeRumour removes userID's like of rumourID. See unreact.
func (s *Store) UnlikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error {
	return s.unreact(ctx, rumourID, userID, ReactionLike)
}

// UndislikeRumour removes userID's dislike of rumourID. See unreact.
func (s *Store) UndislikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error {
	return s.unreact(ctx, rumourID, userID, ReactionDislike)
}

// react sets userID's reaction to rumourID. It is idempotent: repeating the
// same reaction is a no-op. Choosing the other reaction switches the existing
// row, and reacting after a removal restores the same row via ON CONFLICT
// rather than erroring on the (rumour_id, user_id) unique constraint. It is a
// single statement, so a concurrent like and dislike from the same user
// leave exactly one of them, never two rows.
func (s *Store) react(ctx context.Context, rumourID, userID uuid.UUID, reaction Reaction) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO likes (rumour_id, user_id, reaction)
		VALUES ($1, $2, $3)
		ON CONFLICT (rumour_id, user_id)
		DO UPDATE SET reaction = EXCLUDED.reaction, deleted_at = NULL`,
		rumourID, userID, string(reaction))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgForeignKeyViolation {
			return ErrRumourNotFound
		}
		return fmt.Errorf("store: %s rumour: %w", reaction, err)
	}
	return nil
}

// unreact soft-deletes userID's reaction to rumourID, but only when it is
// the given reaction: DELETE /like must not remove a dislike. It is a no-op
// (not an error) when there is no matching active reaction, which matches
// DELETE's idempotency.
func (s *Store) unreact(ctx context.Context, rumourID, userID uuid.UUID, reaction Reaction) error {
	exists, err := s.RumourExists(ctx, rumourID)
	if err != nil {
		return fmt.Errorf("store: un%s rumour: %w", reaction, err)
	}
	if !exists {
		return ErrRumourNotFound
	}

	if _, err := s.Pool.Exec(ctx, `
		UPDATE likes SET deleted_at = now()
		WHERE rumour_id = $1 AND user_id = $2 AND reaction = $3 AND deleted_at IS NULL`,
		rumourID, userID, string(reaction)); err != nil {
		return fmt.Errorf("store: un%s rumour: %w", reaction, err)
	}
	return nil
}
