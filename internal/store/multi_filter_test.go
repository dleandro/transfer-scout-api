package store_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/models"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

// TestIntegration_ListRumours_MultiValueFilters covers repeated club and
// league ids (OR within a dimension), the default AND across dimensions,
// and MatchAny's OR across them (dec_01M8VZ81GMHBY4B8P7F62AMDXD).
func TestIntegration_ListRumours_MultiValueFilters(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	newLeague := func() uuid.UUID {
		var id uuid.UUID
		if err := s.Pool.QueryRow(ctx, `INSERT INTO leagues (name) VALUES ($1) RETURNING id`,
			uniqueName("Multi Filter League")).Scan(&id); err != nil {
			t.Fatalf("insert league: %v", err)
		}
		return id
	}
	newClub := func(leagueID uuid.UUID) uuid.UUID {
		var id uuid.UUID
		if err := s.Pool.QueryRow(ctx, `INSERT INTO clubs (name, league_id) VALUES ($1, $2) RETURNING id`,
			uniqueName("Multi Filter Club"), leagueID).Scan(&id); err != nil {
			t.Fatalf("insert club: %v", err)
		}
		return id
	}

	leagueL, leagueM := newLeague(), newLeague()
	clubX, clubY, clubZ := newClub(leagueL), newClub(leagueM), newClub(leagueM)
	clubW := newClub(newLeague()) // in neither L nor M

	player, err := s.GetOrCreatePlayer(ctx, uniqueName("Multi Filter Player"))
	if err != nil {
		t.Fatalf("get or create player: %v", err)
	}
	rumour := func(from *uuid.UUID, to uuid.UUID) uuid.UUID {
		r, _, err := s.UpsertRumour(ctx, store.UpsertRumourParams{
			PlayerID: player, FromClubID: from, ToClubID: to, TransferWindow: uniqueName("window"),
			Status: models.StatusRumoured,
		})
		if err != nil {
			t.Fatalf("upsert rumour: %v", err)
		}
		return r.ID
	}
	toX := rumour(nil, clubX)     // club X, league L
	yToW := rumour(&clubY, clubW) // club Y (selling side), league M
	toZ := rumour(nil, clubZ)     // club Z, league M
	toW := rumour(nil, clubW)     // nothing selected below
	all := []uuid.UUID{toX, yToW, toZ, toW}

	cases := []struct {
		name   string
		filter store.RumourFilter
		want   []uuid.UUID
	}{
		{"two clubs match either", store.RumourFilter{ClubIDs: []uuid.UUID{clubX, clubY}}, []uuid.UUID{toX, yToW}},
		{"two leagues match either", store.RumourFilter{LeagueIDs: []uuid.UUID{leagueL, leagueM}}, []uuid.UUID{toX, yToW, toZ}},
		{"clubs AND leagues by default", store.RumourFilter{ClubIDs: []uuid.UUID{clubX, clubY}, LeagueIDs: []uuid.UUID{leagueM}}, []uuid.UUID{yToW}},
		{"MatchAny ORs clubs with leagues", store.RumourFilter{ClubIDs: []uuid.UUID{clubX}, LeagueIDs: []uuid.UUID{leagueM}, MatchAny: true}, []uuid.UUID{toX, yToW, toZ}},
		{"MatchAny with only clubs is just the club set", store.RumourFilter{ClubIDs: []uuid.UUID{clubZ}, MatchAny: true}, []uuid.UUID{toZ}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items, _, err := s.ListRumours(ctx, 100, 0, tc.filter, nil)
			if err != nil {
				t.Fatalf("list rumours: %v", err)
			}
			want := map[uuid.UUID]bool{}
			for _, id := range tc.want {
				want[id] = true
			}
			for _, id := range all {
				if got := containsID(items, id); got != want[id] {
					t.Errorf("rumour %v matched = %v, want %v", id, got, want[id])
				}
			}
		})
	}

	t.Run("MatchAny still ANDs the player filter", func(t *testing.T) {
		other, err := s.GetOrCreatePlayer(ctx, uniqueName("Multi Filter Other Player"))
		if err != nil {
			t.Fatalf("get or create player: %v", err)
		}
		items, _, err := s.ListRumours(ctx, 100, 0, store.RumourFilter{
			ClubIDs: []uuid.UUID{clubX}, LeagueIDs: []uuid.UUID{leagueM}, MatchAny: true, PlayerID: &other,
		}, nil)
		if err != nil {
			t.Fatalf("list rumours: %v", err)
		}
		for _, id := range all {
			if containsID(items, id) {
				t.Errorf("rumour %v matched despite a player filter for someone else", id)
			}
		}
	})
}
