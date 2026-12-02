package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/store"
)

// createTestLeague inserts a league of its own, so tests never touch the
// roster leagues other tests read.
func createTestLeague(t *testing.T, s *store.Store) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := s.Pool.QueryRow(context.Background(), `INSERT INTO leagues (name) VALUES ($1) RETURNING id`,
		uniqueName("Follow Test League")).Scan(&id); err != nil {
		t.Fatalf("insert test league: %v", err)
	}
	return id
}

// createRumourBetween inserts a rumour moving a new player from fromClub
// (nil for none) to toClub.
func createRumourBetween(t *testing.T, s *store.Store, fromClub *uuid.UUID, toClub uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var playerID, rumourID uuid.UUID
	if err := s.Pool.QueryRow(ctx, `INSERT INTO players (name) VALUES ($1) RETURNING id`,
		uniqueName("League Follow Player")).Scan(&playerID); err != nil {
		t.Fatalf("insert player: %v", err)
	}
	if err := s.Pool.QueryRow(ctx, `
		INSERT INTO rumours (player_id, from_club_id, to_club_id, transfer_window, status)
		VALUES ($1, $2, $3, $4, 'rumoured') RETURNING id`,
		playerID, fromClub, toClub, uniqueName("window")).Scan(&rumourID); err != nil {
		t.Fatalf("insert rumour: %v", err)
	}
	return rumourID
}

func createClubIn(t *testing.T, s *store.Store, leagueID *uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := s.Pool.QueryRow(context.Background(), `INSERT INTO clubs (name, league_id) VALUES ($1, $2) RETURNING id`,
		uniqueName("League Follow Club"), leagueID).Scan(&id); err != nil {
		t.Fatalf("insert club: %v", err)
	}
	return id
}

func leagueFollowed(t *testing.T, s *store.Store, viewer *uuid.UUID, leagueID uuid.UUID) bool {
	t.Helper()
	leagues, err := s.ListLeagues(context.Background(), viewer)
	if err != nil {
		t.Fatalf("ListLeagues: %v", err)
	}
	for _, l := range leagues {
		if l.ID == leagueID {
			return l.FollowedByMe
		}
	}
	t.Fatalf("league %s not listed", leagueID)
	return false
}

func TestIntegration_FollowLeague_IsIdempotentRestoresAfterUnfollowAndIsPerViewer(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	leagueID := createTestLeague(t, s)
	_, userID := createTestClubAndUser(t, s)
	other, err := s.UpsertUser(ctx, "google-sub-"+uuid.NewString(), "league-other@example.com", "Other", "")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}

	for i := 0; i < 2; i++ {
		if err := s.FollowLeague(ctx, userID, leagueID); err != nil {
			t.Fatalf("FollowLeague #%d: %v", i+1, err)
		}
	}
	if !leagueFollowed(t, s, &userID, leagueID) {
		t.Error("followed_by_me = false for the follower, want true")
	}
	if leagueFollowed(t, s, &other.ID, leagueID) {
		t.Error("followed_by_me = true for a different user, want false")
	}
	if leagueFollowed(t, s, nil, leagueID) {
		t.Error("followed_by_me = true for an anonymous viewer, want false")
	}

	if err := s.UnfollowLeague(ctx, userID, leagueID); err != nil {
		t.Fatalf("UnfollowLeague: %v", err)
	}
	if leagueFollowed(t, s, &userID, leagueID) {
		t.Error("followed_by_me = true after unfollowing, want false")
	}
	if err := s.UnfollowLeague(ctx, userID, leagueID); err != nil {
		t.Errorf("UnfollowLeague when not following: %v, want a no-op", err)
	}
	if err := s.FollowLeague(ctx, userID, leagueID); err != nil {
		t.Fatalf("FollowLeague after unfollow: %v", err)
	}
	if !leagueFollowed(t, s, &userID, leagueID) {
		t.Error("followed_by_me = false after re-following, want true")
	}
}

func TestIntegration_FollowLeague_UnknownLeagueReturnsErrLeagueNotFound(t *testing.T) {
	s := newTestStore(t)
	_, userID := createTestClubAndUser(t, s)

	if err := s.FollowLeague(context.Background(), userID, uuid.New()); !errors.Is(err, store.ErrLeagueNotFound) {
		t.Errorf("FollowLeague: err = %v, want ErrLeagueNotFound", err)
	}
	if err := s.UnfollowLeague(context.Background(), userID, uuid.New()); !errors.Is(err, store.ErrLeagueNotFound) {
		t.Errorf("UnfollowLeague: err = %v, want ErrLeagueNotFound", err)
	}
}

func TestIntegration_ListRumours_FollowingIncludesRumoursTouchingAFollowedLeague(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	followedLeague, otherLeague := createTestLeague(t, s), createTestLeague(t, s)
	inLeague, alsoInLeague := createClubIn(t, s, &followedLeague), createClubIn(t, s, &followedLeague)
	elsewhere, noLeague := createClubIn(t, s, &otherLeague), createClubIn(t, s, nil)
	followedClub := createClubIn(t, s, nil)
	_, userID := createTestClubAndUser(t, s)

	buying := createRumourBetween(t, s, &elsewhere, inLeague)     // league club buying
	selling := createRumourBetween(t, s, &alsoInLeague, noLeague) // league club selling
	unrelated := createRumourBetween(t, s, &noLeague, elsewhere)
	viaClub := createRumourBetween(t, s, nil, followedClub)

	if err := s.FollowLeague(ctx, userID, followedLeague); err != nil {
		t.Fatalf("FollowLeague: %v", err)
	}
	if err := s.FollowClub(ctx, userID, followedClub); err != nil {
		t.Fatalf("FollowClub: %v", err)
	}

	items, _, err := s.ListRumours(ctx, 100, 0, store.RumourFilter{Following: true}, &userID)
	if err != nil {
		t.Fatalf("ListRumours: %v", err)
	}
	got := map[uuid.UUID]bool{}
	for _, it := range items {
		got[it.ID] = true
	}
	for name, id := range map[string]uuid.UUID{"buying": buying, "selling": selling, "followed club": viaClub} {
		if !got[id] {
			t.Errorf("Following feed is missing the %s rumour", name)
		}
	}
	if got[unrelated] {
		t.Error("Following feed includes a rumour touching neither a followed club nor a followed league")
	}

	if err := s.UnfollowLeague(ctx, userID, followedLeague); err != nil {
		t.Fatalf("UnfollowLeague: %v", err)
	}
	items, _, err = s.ListRumours(ctx, 100, 0, store.RumourFilter{Following: true}, &userID)
	if err != nil {
		t.Fatalf("ListRumours after unfollow: %v", err)
	}
	for _, it := range items {
		if it.ID == buying || it.ID == selling {
			t.Errorf("rumour %s still in the Following feed after unfollowing its league", it.ID)
		}
	}
}
