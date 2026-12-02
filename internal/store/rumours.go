package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dleandro/transfer-scout-api/internal/models"
)

const rumourColumns = `id, player_id, from_club_id, to_club_id, transfer_window, status,
		fee_min_eur, fee_max_eur, summary, confidence, created_at, updated_at`

func scanRumour(row pgxScanner, r *models.Rumour) error {
	return row.Scan(&r.ID, &r.PlayerID, &r.FromClubID, &r.ToClubID, &r.TransferWindow, &r.Status,
		&r.FeeMinEUR, &r.FeeMaxEUR, &r.Summary, &r.Confidence, &r.CreatedAt, &r.UpdatedAt)
}

// pgxScanner is satisfied by both pgx.Row and pgx.Rows.
type pgxScanner interface {
	Scan(dest ...any) error
}

// RumourFeedItem is a rumour joined with the player/club names and crests
// needed to render it without N+1 lookups per row, plus a credibility
// indicator derived from the reliability of its contributing sources.
type RumourFeedItem struct {
	models.Rumour
	PlayerName    string
	ToClubName    string
	ToClubCrest   *string
	FromClubName  *string
	FromClubCrest *string
	// ToClubLeagueID/FromClubLeagueID are the joined clubs.league_id for
	// each side of the deal — free to expose since tc/fc are already
	// joined for the name/crest columns above; nil when that club has no
	// known league (see GetOrCreateClub's league_id comment).
	ToClubLeagueID   *uuid.UUID
	FromClubLeagueID *uuid.UUID
	// Credibility is the average reliability_score (0-100) across the
	// distinct sources that reported this rumour. NULL if the rumour
	// somehow has no events yet.
	Credibility *float64
	// LikeCount and DislikeCount are the active (not removed) likes and
	// dislikes on this rumour — always computed, regardless of viewer.
	LikeCount    int
	DislikeCount int
	// LikedByMe and DislikedByMe report the active reaction of the viewer
	// passed to ListRumours/GetRumourByID. At most one is true; both are
	// always false for a nil (anonymous) viewer.
	LikedByMe    bool
	DislikedByMe bool
}

// rumourFeedSelect's first placeholder ($1) is always the viewer id
// (nullable — a nil viewer makes the liked_by_me subquery's comparison
// never match, which is exactly "not liked by an anonymous viewer").
// Callers number their own placeholders starting at $2.
const rumourFeedSelect = `
	SELECT r.id, r.player_id, r.from_club_id, r.to_club_id, r.transfer_window, r.status,
	       r.fee_min_eur, r.fee_max_eur, r.summary, r.confidence, r.created_at, r.updated_at,
	       p.name, tc.name, tc.crest_url, fc.name, fc.crest_url, tc.league_id, fc.league_id,
	       (SELECT AVG(src.reliability_score)
	          FROM rumour_events re
	          JOIN sources src ON src.id = re.source_id
	         WHERE re.rumour_id = r.id) AS credibility,
	       (SELECT COUNT(*) FROM likes lk
	         WHERE lk.rumour_id = r.id AND lk.reaction = 'like' AND lk.deleted_at IS NULL) AS like_count,
	       (SELECT COUNT(*) FROM likes dk
	         WHERE dk.rumour_id = r.id AND dk.reaction = 'dislike' AND dk.deleted_at IS NULL) AS dislike_count,
	       EXISTS (SELECT 1 FROM likes vlk
	                WHERE vlk.rumour_id = r.id AND vlk.user_id = $1 AND vlk.reaction = 'like'
	                  AND vlk.deleted_at IS NULL) AS liked_by_me,
	       EXISTS (SELECT 1 FROM likes vdk
	                WHERE vdk.rumour_id = r.id AND vdk.user_id = $1 AND vdk.reaction = 'dislike'
	                  AND vdk.deleted_at IS NULL) AS disliked_by_me
	FROM rumours r
	JOIN players p ON p.id = r.player_id
	JOIN clubs tc ON tc.id = r.to_club_id
	LEFT JOIN clubs fc ON fc.id = r.from_club_id`

func scanRumourFeedItem(row pgxScanner, item *RumourFeedItem) error {
	return row.Scan(&item.ID, &item.PlayerID, &item.FromClubID, &item.ToClubID, &item.TransferWindow, &item.Status,
		&item.FeeMinEUR, &item.FeeMaxEUR, &item.Summary, &item.Confidence, &item.CreatedAt, &item.UpdatedAt,
		&item.PlayerName, &item.ToClubName, &item.ToClubCrest, &item.FromClubName, &item.FromClubCrest,
		&item.ToClubLeagueID, &item.FromClubLeagueID,
		&item.Credibility, &item.LikeCount, &item.DislikeCount, &item.LikedByMe, &item.DislikedByMe)
}

// RumourFilter narrows ListRumours to rumours involving given clubs, a
// player, and/or given leagues. A nil/empty field means "don't filter on
// this". ClubIDs and LeagueIDs both match either side of the deal
// (to_club_id OR from_club_id, resp. tc.league_id OR fc.league_id) — a fan
// of a selling club/league cares about outgoing rumours too. Several ids in
// one field combine with OR ("Arsenal or Chelsea"). Non-empty fields
// combine with AND, except that MatchAny ORs ClubIDs with LeagueIDs ("my
// clubs or my leagues", the favourites rule; dec_01M8VZ81GMHBY4B8P7F62AMDXD).
// PlayerID and Following always AND with the rest.
//
// LeagueIDs reads tc.league_id/fc.league_id directly rather than a new
// JOIN/EXISTS against clubs: rumourFeedSelect already joins tc/fc for the
// name/crest columns, so the league_id column is already there for free.
//
// Following narrows to rumours touching (either side, same as ClubID) any
// club the viewer passed to ListRumours actively follows, or any club in a
// league the viewer follows (tc.league_id/fc.league_id, as LeagueID reads). It only ever
// matches for a non-nil viewerID: the underlying EXISTS subquery compares
// against viewerID, so Following=true with a nil (anonymous) viewer
// matches zero rows rather than erroring or silently ignoring the filter —
// same "nil viewer never matches" convention as LikedByMe/FollowedByMe.
type RumourFilter struct {
	ClubIDs   []uuid.UUID
	PlayerID  *uuid.UUID
	LeagueIDs []uuid.UUID
	Following bool
	MatchAny  bool
}

// ListRumours returns the most recently updated rumours matching filter,
// enriched with player/club names and crests, one page at a time
// (limit/offset), along with whether a further page exists beyond this
// one. viewerID (nil for an anonymous caller) controls each item's
// LikedByMe.
//
// hasMore is computed by requesting limit+1 rows and trimming the extra
// one if present, rather than a separate COUNT(*) query — cheaper, and
// avoids a second round trip for every page.
func (s *Store) ListRumours(ctx context.Context, limit, offset int, filter RumourFilter, viewerID *uuid.UUID) (items []RumourFeedItem, hasMore bool, err error) {
	args := []any{viewerID}
	var conditions []string
	argN := 2
	// = ANY keeps the page one statement however many ids are passed, and
	// still lets the to/from club indexes apply.
	var placeConditions []string
	if len(filter.ClubIDs) > 0 {
		placeConditions = append(placeConditions,
			fmt.Sprintf("(r.to_club_id = ANY($%d::uuid[]) OR r.from_club_id = ANY($%d::uuid[]))", argN, argN))
		args = append(args, filter.ClubIDs)
		argN++
	}
	if len(filter.LeagueIDs) > 0 {
		placeConditions = append(placeConditions,
			fmt.Sprintf("(tc.league_id = ANY($%d::uuid[]) OR fc.league_id = ANY($%d::uuid[]))", argN, argN))
		args = append(args, filter.LeagueIDs)
		argN++
	}
	if filter.MatchAny && len(placeConditions) > 1 {
		conditions = append(conditions, "("+strings.Join(placeConditions, " OR ")+")")
	} else {
		conditions = append(conditions, placeConditions...)
	}
	if filter.PlayerID != nil {
		conditions = append(conditions, fmt.Sprintf("r.player_id = $%d", argN))
		args = append(args, *filter.PlayerID)
		argN++
	}
	if filter.Following {
		// $1 is already viewerID (see rumourFeedSelect's comment) — no new
		// placeholder needed.
		conditions = append(conditions, `(EXISTS (
			SELECT 1 FROM follows f
			WHERE f.user_id = $1 AND f.deleted_at IS NULL
			  AND (f.club_id = r.to_club_id OR f.club_id = r.from_club_id))
		OR EXISTS (
			SELECT 1 FROM league_follows lf
			WHERE lf.user_id = $1 AND lf.deleted_at IS NULL
			  AND (lf.league_id = tc.league_id OR lf.league_id = fc.league_id)))`)
	}

	query := rumourFeedSelect
	if len(conditions) > 0 {
		query += "\n\tWHERE " + strings.Join(conditions, " AND ")
	}
	query += fmt.Sprintf(`
		ORDER BY r.updated_at DESC
		LIMIT $%d OFFSET $%d`, argN, argN+1)
	args = append(args, limit+1, offset)

	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	for rows.Next() {
		var item RumourFeedItem
		if err := scanRumourFeedItem(rows, &item); err != nil {
			return nil, false, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	if len(items) > limit {
		items = items[:limit]
		hasMore = true
	}
	return items, hasMore, nil
}

// RumourExists reports whether a rumour with this id exists. Used by
// handlers that need a cheap existence check without fetching the full
// rumour + event timeline — e.g. handleListComments's 404 path.
func (s *Store) RumourExists(ctx context.Context, id uuid.UUID) (bool, error) {
	var exists bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM rumours WHERE id = $1)`, id).Scan(&exists)
	return exists, err
}

// RumourEventItem is a rumour_event joined with the source name and
// article URL/title needed to render a timeline entry.
type RumourEventItem struct {
	models.RumourEvent
	SourceName   string
	ArticleURL   string
	ArticleTitle string
}

// GetRumourByID returns a single rumour (enriched with player/club
// names and crests) and its full event timeline, oldest first, each
// event enriched with its source name and article URL/title. viewerID
// (nil for an anonymous caller) controls the item's LikedByMe. Returns
// ErrRumourNotFound when no rumour has this id.
func (s *Store) GetRumourByID(ctx context.Context, id uuid.UUID, viewerID *uuid.UUID) (*RumourFeedItem, []RumourEventItem, error) {
	var item RumourFeedItem
	if err := scanRumourFeedItem(s.Pool.QueryRow(ctx, rumourFeedSelect+` WHERE r.id = $2`, viewerID, id), &item); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, ErrRumourNotFound
		}
		return nil, nil, err
	}

	rows, err := s.Pool.Query(ctx, `
		SELECT e.id, e.rumour_id, e.article_id, e.source_id, e.status,
		       e.fee_min_eur, e.fee_max_eur, e.summary, e.confidence, e.created_at,
		       s.name, a.url, a.title
		FROM rumour_events e
		JOIN sources s ON s.id = e.source_id
		JOIN articles a ON a.id = e.article_id
		WHERE e.rumour_id = $1
		ORDER BY e.created_at`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var events []RumourEventItem
	for rows.Next() {
		var ev RumourEventItem
		if err := rows.Scan(&ev.ID, &ev.RumourID, &ev.ArticleID, &ev.SourceID, &ev.Status,
			&ev.FeeMinEUR, &ev.FeeMaxEUR, &ev.Summary, &ev.Confidence, &ev.CreatedAt,
			&ev.SourceName, &ev.ArticleURL, &ev.ArticleTitle); err != nil {
			return nil, nil, err
		}
		events = append(events, ev)
	}
	return &item, events, rows.Err()
}

// UpsertRumourParams are the inputs to UpsertRumour, derived from a single
// article's extraction result.
type UpsertRumourParams struct {
	PlayerID       uuid.UUID
	FromClubID     *uuid.UUID
	ToClubID       uuid.UUID
	TransferWindow string
	Status         models.RumourStatus
	FeeMinEUR      *float64
	FeeMaxEUR      *float64
	Summary        *string
	Confidence     *float64
}

// UpsertRumour creates or updates the rumour thread for
// (player_id, to_club_id, transfer_window). Status only ever moves forward
// (models.RumourStatus.IsForwardTransition — a later "talks" report never
// rolls back an "advanced" rumour); the fee range widens to span every
// reported figure (LEAST/GREATEST, which Postgres treats NULL as "ignore"
// for); summary/confidence take the latest report.
//
// justResolved reports whether this call is what moved the rumour from a
// non-terminal status into a terminal one (confirmed/collapsed) — true
// exactly once per rumour, on the first upsert that resolves it, since
// every subsequent upsert sees the rumour already terminal. Callers use
// this to trigger a one-time side effect (e.g. nudging source
// reliability) rather than repeating it on every later report.
//
// Not wrapped in a transaction: safe under cmd/extract's current
// single-process, sequential-batch execution model (articles are
// processed one at a time in a loop), but a second extraction worker
// running concurrently against the same player/club/window could race on
// the read-then-decide-status step. Add a `SELECT ... FOR UPDATE`
// transaction here first if extraction is ever parallelized.
func (s *Store) UpsertRumour(ctx context.Context, p UpsertRumourParams) (rumour models.Rumour, justResolved bool, err error) {
	var existing models.Rumour
	err = scanRumour(s.Pool.QueryRow(ctx, `
		SELECT `+rumourColumns+` FROM rumours
		WHERE player_id = $1 AND to_club_id = $2 AND transfer_window = $3`,
		p.PlayerID, p.ToClubID, p.TransferWindow), &existing)

	finalStatus := p.Status
	wasTerminal := false
	switch {
	case err == nil:
		wasTerminal = existing.Status.IsTerminal()
		if !existing.Status.IsForwardTransition(p.Status) {
			finalStatus = existing.Status
		}
	case errors.Is(err, pgx.ErrNoRows):
		// No existing rumour — nothing to compare against.
	default:
		return models.Rumour{}, false, err
	}

	var r models.Rumour
	err = scanRumour(s.Pool.QueryRow(ctx, `
		INSERT INTO rumours (player_id, from_club_id, to_club_id, transfer_window, status, fee_min_eur, fee_max_eur, summary, confidence)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (player_id, to_club_id, transfer_window) DO UPDATE SET
			from_club_id = COALESCE(EXCLUDED.from_club_id, rumours.from_club_id),
			status = $5,
			fee_min_eur = LEAST(rumours.fee_min_eur, EXCLUDED.fee_min_eur),
			fee_max_eur = GREATEST(rumours.fee_max_eur, EXCLUDED.fee_max_eur),
			summary = EXCLUDED.summary,
			confidence = EXCLUDED.confidence,
			updated_at = now()
		RETURNING `+rumourColumns,
		p.PlayerID, p.FromClubID, p.ToClubID, p.TransferWindow, finalStatus,
		p.FeeMinEUR, p.FeeMaxEUR, p.Summary, p.Confidence), &r)
	if err != nil {
		return models.Rumour{}, false, err
	}
	return r, !wasTerminal && r.Status.IsTerminal(), nil
}

// NudgeSourceReliability adjusts reliability_score by delta (clamped to
// [0, 100]) for every source with at least one rumour_event on rumourID.
// Intended to be called once per rumour resolution — see UpsertRumour's
// justResolved.
func (s *Store) NudgeSourceReliability(ctx context.Context, rumourID uuid.UUID, delta float64) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE sources
		SET reliability_score = LEAST(100, GREATEST(0, reliability_score + $2))
		WHERE id IN (SELECT DISTINCT source_id FROM rumour_events WHERE rumour_id = $1)`,
		rumourID, delta)
	return err
}

// RumourEventParams are the inputs to InsertRumourEvent.
type RumourEventParams struct {
	RumourID   uuid.UUID
	ArticleID  uuid.UUID
	SourceID   uuid.UUID
	Status     models.RumourStatus
	FeeMinEUR  *float64
	FeeMaxEUR  *float64
	Summary    *string
	Confidence *float64
}

// InsertRumourEvent appends a timeline event. Idempotent per
// (rumour_id, article_id) — re-running extraction for the same article
// does not duplicate its event.
func (s *Store) InsertRumourEvent(ctx context.Context, p RumourEventParams) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO rumour_events (rumour_id, article_id, source_id, status, fee_min_eur, fee_max_eur, summary, confidence)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (rumour_id, article_id) DO NOTHING`,
		p.RumourID, p.ArticleID, p.SourceID, p.Status, p.FeeMinEUR, p.FeeMaxEUR, p.Summary, p.Confidence)
	return err
}
