package api

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/models"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

func TestNewRumourView_OmitsFromClubWhenAbsent(t *testing.T) {
	item := store.RumourFeedItem{
		Rumour: models.Rumour{
			ID:       uuid.New(),
			PlayerID: uuid.New(),
			ToClubID: uuid.New(),
			Status:   models.StatusRumoured,
		},
		PlayerName: "Test Player",
		ToClubName: "Test Club",
	}

	v := newRumourView(item)

	if v.FromClub != nil {
		t.Errorf("expected FromClub to be nil when FromClubID is absent, got %+v", v.FromClub)
	}
	if v.Player.Name != "Test Player" || v.ToClub.Name != "Test Club" {
		t.Errorf("player/club names not carried through: %+v", v)
	}
}

func TestNewRumourView_PopulatesFromClubWhenPresent(t *testing.T) {
	fromClubID := uuid.New()
	fromClubName := "Origin Club"
	crest := "https://example.com/crest.png"

	item := store.RumourFeedItem{
		Rumour: models.Rumour{
			ID:         uuid.New(),
			PlayerID:   uuid.New(),
			ToClubID:   uuid.New(),
			FromClubID: &fromClubID,
			Status:     models.StatusTalks,
		},
		PlayerName:    "Test Player",
		ToClubName:    "Test Club",
		FromClubName:  &fromClubName,
		FromClubCrest: &crest,
	}

	v := newRumourView(item)

	if v.FromClub == nil {
		t.Fatal("expected FromClub to be populated when FromClubID is present")
	}
	if v.FromClub.ID != fromClubID || v.FromClub.Name != fromClubName || v.FromClub.CrestURL == nil || *v.FromClub.CrestURL != crest {
		t.Errorf("unexpected from_club view: %+v", v.FromClub)
	}
}

func TestNewRumourView_ExposesToClubCrest(t *testing.T) {
	crest := "https://upload.wikimedia.org/wikipedia/en/5/53/Arsenal_FC.svg"

	item := store.RumourFeedItem{
		Rumour: models.Rumour{
			ID:       uuid.New(),
			PlayerID: uuid.New(),
			ToClubID: uuid.New(),
			Status:   models.StatusRumoured,
		},
		PlayerName:  "Test Player",
		ToClubName:  "Arsenal",
		ToClubCrest: &crest,
	}

	v := newRumourView(item)

	if v.ToClub.CrestURL == nil || *v.ToClub.CrestURL != crest {
		t.Errorf("expected to_club crest_url %q to be exposed, got %+v", crest, v.ToClub.CrestURL)
	}
}

func TestNewRumourView_OmitsToClubCrestWhenAbsent(t *testing.T) {
	item := store.RumourFeedItem{
		Rumour: models.Rumour{
			ID:       uuid.New(),
			PlayerID: uuid.New(),
			ToClubID: uuid.New(),
			Status:   models.StatusRumoured,
		},
		PlayerName: "Test Player",
		ToClubName: "Unmapped Club",
	}

	v := newRumourView(item)

	if v.ToClub.CrestURL != nil {
		t.Errorf("expected nil crest_url for an unmapped club, got %q", *v.ToClub.CrestURL)
	}
}

func TestNewRumourView_CarriesLikeCountAndLikedByMe(t *testing.T) {
	item := store.RumourFeedItem{
		Rumour: models.Rumour{
			ID:       uuid.New(),
			PlayerID: uuid.New(),
			ToClubID: uuid.New(),
			Status:   models.StatusRumoured,
		},
		PlayerName: "Test Player",
		ToClubName: "Test Club",
		LikeCount:  3,
		LikedByMe:  true,
	}

	v := newRumourView(item)

	if v.LikeCount != 3 {
		t.Errorf("LikeCount = %d, want 3", v.LikeCount)
	}
	if !v.LikedByMe {
		t.Error("LikedByMe = false, want true")
	}
}

func TestNewRumourView_LikeCountAndLikedByMeAreUnconditionalInJSON(t *testing.T) {
	item := store.RumourFeedItem{
		Rumour: models.Rumour{
			ID:       uuid.New(),
			PlayerID: uuid.New(),
			ToClubID: uuid.New(),
			Status:   models.StatusRumoured,
		},
		PlayerName: "Test Player",
		ToClubName: "Test Club",
	}

	body, err := json.Marshal(newRumourView(item))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := decoded["like_count"]; !ok {
		t.Error("expected like_count present in JSON even at zero value (unconditional, public)")
	}
	if _, ok := decoded["liked_by_me"]; !ok {
		t.Error("expected liked_by_me present in JSON even at false (unconditional)")
	}
	for _, key := range []string{"dislike_count", "disliked_by_me"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("expected %s present in JSON even at its zero value", key)
		}
	}
	if v, ok := decoded["satisfaction_pct"]; !ok || v != nil {
		t.Errorf("satisfaction_pct = %v (present=%v), want an explicit null with no reactions", v, ok)
	}
}

func TestSatisfactionPct(t *testing.T) {
	cases := []struct {
		likes, dislikes int
		want            *float64
	}{
		{0, 0, nil},
		{3, 0, ptr(100.0)},
		{0, 2, ptr(0.0)},
		{1, 3, ptr(25.0)},
		{2, 1, ptr(200.0 / 3)},
	}
	for _, tc := range cases {
		got := satisfactionPct(tc.likes, tc.dislikes)
		switch {
		case tc.want == nil && got != nil:
			t.Errorf("satisfactionPct(%d, %d) = %v, want nil", tc.likes, tc.dislikes, *got)
		case tc.want != nil && (got == nil || *got != *tc.want):
			t.Errorf("satisfactionPct(%d, %d) = %v, want %v", tc.likes, tc.dislikes, got, *tc.want)
		}
	}
}

func TestNewRumourView_CarriesDislikesAndSatisfaction(t *testing.T) {
	item := store.RumourFeedItem{
		Rumour:       models.Rumour{ID: uuid.New(), PlayerID: uuid.New(), ToClubID: uuid.New(), Status: models.StatusRumoured},
		LikeCount:    3,
		DislikeCount: 1,
		DislikedByMe: true,
	}

	v := newRumourView(item)

	if v.DislikeCount != 1 || !v.DislikedByMe || v.LikedByMe {
		t.Errorf("dislike fields = count %d, disliked %v, liked %v; want 1, true, false", v.DislikeCount, v.DislikedByMe, v.LikedByMe)
	}
	if v.SatisfactionPct == nil || *v.SatisfactionPct != 75 {
		t.Errorf("SatisfactionPct = %v, want 75", v.SatisfactionPct)
	}
}

func TestNewRumourView_ExposesLeagueIDOnClubsWhenPresent(t *testing.T) {
	fromClubID := uuid.New()
	toLeagueID := uuid.New()
	fromLeagueID := uuid.New()

	item := store.RumourFeedItem{
		Rumour: models.Rumour{
			ID:         uuid.New(),
			PlayerID:   uuid.New(),
			ToClubID:   uuid.New(),
			FromClubID: &fromClubID,
			Status:     models.StatusRumoured,
		},
		PlayerName:       "Test Player",
		ToClubName:       "Test Club",
		FromClubName:     new(string),
		ToClubLeagueID:   &toLeagueID,
		FromClubLeagueID: &fromLeagueID,
	}

	v := newRumourView(item)

	if v.ToClub.LeagueID == nil || *v.ToClub.LeagueID != toLeagueID {
		t.Errorf("ToClub.LeagueID = %v, want %v", v.ToClub.LeagueID, toLeagueID)
	}
	if v.FromClub == nil || v.FromClub.LeagueID == nil || *v.FromClub.LeagueID != fromLeagueID {
		t.Errorf("FromClub.LeagueID = %v, want %v", v.FromClub, fromLeagueID)
	}
}

func TestNewRumourView_OmitsLeagueIDOnClubsWhenAbsent(t *testing.T) {
	item := store.RumourFeedItem{
		Rumour: models.Rumour{
			ID:       uuid.New(),
			PlayerID: uuid.New(),
			ToClubID: uuid.New(),
			Status:   models.StatusRumoured,
		},
		PlayerName: "Test Player",
		ToClubName: "Unmapped Club",
	}

	v := newRumourView(item)

	if v.ToClub.LeagueID != nil {
		t.Errorf("expected nil league_id for a leagueless club, got %v", *v.ToClub.LeagueID)
	}
}

func TestNewRumourEventView_CarriesSourceAndArticle(t *testing.T) {
	ev := store.RumourEventItem{
		RumourEvent: models.RumourEvent{
			ID:       uuid.New(),
			SourceID: uuid.New(),
			Status:   models.StatusAdvanced,
		},
		SourceName:   "Test Source",
		ArticleURL:   "https://example.com/article",
		ArticleTitle: "Test Article Title",
	}

	v := newRumourEventView(ev)

	if v.Source.Name != "Test Source" {
		t.Errorf("unexpected source name: %s", v.Source.Name)
	}
	if v.Article.URL != "https://example.com/article" || v.Article.Title != "Test Article Title" {
		t.Errorf("unexpected article view: %+v", v.Article)
	}
	if v.Status != models.StatusAdvanced {
		t.Errorf("unexpected status: %s", v.Status)
	}
}

func ptr[T any](v T) *T { return &v }
