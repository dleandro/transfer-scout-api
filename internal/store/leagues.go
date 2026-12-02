package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dleandro/transfer-scout-api/internal/models"
)

// ErrLeagueNotFound is returned by FollowLeague/UnfollowLeague when
// league_id doesn't reference a real league, so the handler can map it to a
// 404 instead of a generic 500.
var ErrLeagueNotFound = errors.New("store: league not found")

// LeagueFeedItem is a league plus whether the viewer passed to ListLeagues
// follows it — mirrors ClubFeedItem.
type LeagueFeedItem struct {
	models.League
	// FollowedByMe is always false for a nil (anonymous) viewer.
	FollowedByMe bool `json:"followed_by_me"`
}

// ListLeagues returns every league, alphabetically by name, with whether
// viewerID (nil for an anonymous caller) follows each. Unbounded (no
// pagination) — same reasoning as ListClubs/ListPlayers at current scale.
func (s *Store) ListLeagues(ctx context.Context, viewerID *uuid.UUID) ([]LeagueFeedItem, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT l.id, l.name, l.short_name, l.created_at,
		       EXISTS (SELECT 1 FROM league_follows lf
		                WHERE lf.league_id = l.id AND lf.user_id = $1 AND lf.deleted_at IS NULL) AS followed_by_me
		FROM leagues l
		ORDER BY l.name`, viewerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var leagues []LeagueFeedItem
	for rows.Next() {
		var l LeagueFeedItem
		if err := rows.Scan(&l.ID, &l.Name, &l.ShortName, &l.CreatedAt, &l.FollowedByMe); err != nil {
			return nil, err
		}
		leagues = append(leagues, l)
	}
	return leagues, rows.Err()
}

// FollowLeague records userID's follow of leagueID. Idempotent, and a
// re-follow after an unfollow restores the same row. Mirrors FollowClub.
func (s *Store) FollowLeague(ctx context.Context, userID, leagueID uuid.UUID) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO league_follows (user_id, league_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id, league_id) DO UPDATE SET deleted_at = NULL`,
		userID, leagueID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgForeignKeyViolation {
			return ErrLeagueNotFound
		}
		return fmt.Errorf("store: follow league: %w", err)
	}
	return nil
}

// UnfollowLeague soft-deletes userID's follow of leagueID, if any; a no-op
// when there is none. Mirrors UnfollowClub, including the 404 on an unknown
// league.
func (s *Store) UnfollowLeague(ctx context.Context, userID, leagueID uuid.UUID) error {
	var exists bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM leagues WHERE id = $1)`, leagueID).Scan(&exists); err != nil {
		return fmt.Errorf("store: unfollow league: %w", err)
	}
	if !exists {
		return ErrLeagueNotFound
	}

	if _, err := s.Pool.Exec(ctx, `
		UPDATE league_follows SET deleted_at = now()
		WHERE user_id = $1 AND league_id = $2 AND deleted_at IS NULL`,
		userID, leagueID); err != nil {
		return fmt.Errorf("store: unfollow league: %w", err)
	}
	return nil
}
