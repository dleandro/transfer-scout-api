package api

import (
	"time"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/models"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

type playerView struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type clubView struct {
	ID       uuid.UUID  `json:"id"`
	Name     string     `json:"name"`
	CrestURL *string    `json:"crest_url,omitempty"`
	LeagueID *uuid.UUID `json:"league_id,omitempty"`
}

type rumourView struct {
	ID             uuid.UUID           `json:"id"`
	Player         playerView          `json:"player"`
	FromClub       *clubView           `json:"from_club,omitempty"`
	ToClub         clubView            `json:"to_club"`
	TransferWindow string              `json:"transfer_window"`
	Status         models.RumourStatus `json:"status"`
	FeeMinEUR      *float64            `json:"fee_min_eur,omitempty"`
	FeeMaxEUR      *float64            `json:"fee_max_eur,omitempty"`
	Summary        *string             `json:"summary,omitempty"`
	Confidence     *float64            `json:"confidence,omitempty"`
	// Credibility is the average reliability_score (0-100) across this
	// rumour's contributing sources — see store.RumourFeedItem.
	Credibility *float64 `json:"credibility,omitempty"`
	// The reaction fields are unconditional (no omitempty): a rumour with
	// no reactions still reports like_count: 0, an anonymous viewer still
	// reports liked_by_me: false, and satisfaction_pct is an explicit null
	// rather than a missing field.
	LikeCount    int  `json:"like_count"`
	DislikeCount int  `json:"dislike_count"`
	LikedByMe    bool `json:"liked_by_me"`
	DislikedByMe bool `json:"disliked_by_me"`
	// SatisfactionPct is the share of reactions that are likes, 0-100. See
	// satisfactionPct.
	SatisfactionPct *float64  `json:"satisfaction_pct"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// satisfactionPct is likes / (likes + dislikes) * 100, or nil when there
// are no reactions: "nobody has voted" must not read as 0% satisfied.
func satisfactionPct(likes, dislikes int) *float64 {
	total := likes + dislikes
	if total == 0 {
		return nil
	}
	pct := float64(likes) * 100 / float64(total)
	return &pct
}

func newRumourView(item store.RumourFeedItem) rumourView {
	v := rumourView{
		ID:              item.ID,
		Player:          playerView{ID: item.PlayerID, Name: item.PlayerName},
		ToClub:          clubView{ID: item.ToClubID, Name: item.ToClubName, CrestURL: item.ToClubCrest, LeagueID: item.ToClubLeagueID},
		TransferWindow:  item.TransferWindow,
		Status:          item.Status,
		FeeMinEUR:       item.FeeMinEUR,
		FeeMaxEUR:       item.FeeMaxEUR,
		Summary:         item.Summary,
		Confidence:      item.Confidence,
		Credibility:     item.Credibility,
		LikeCount:       item.LikeCount,
		DislikeCount:    item.DislikeCount,
		LikedByMe:       item.LikedByMe,
		DislikedByMe:    item.DislikedByMe,
		SatisfactionPct: satisfactionPct(item.LikeCount, item.DislikeCount),
		CreatedAt:       item.CreatedAt,
		UpdatedAt:       item.UpdatedAt,
	}
	if item.FromClubID != nil {
		name := ""
		if item.FromClubName != nil {
			name = *item.FromClubName
		}
		v.FromClub = &clubView{ID: *item.FromClubID, Name: name, CrestURL: item.FromClubCrest, LeagueID: item.FromClubLeagueID}
	}
	return v
}

type sourceView struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type articleView struct {
	ID    uuid.UUID `json:"id"`
	URL   string    `json:"url"`
	Title string    `json:"title"`
}

type rumourEventView struct {
	ID         uuid.UUID           `json:"id"`
	Status     models.RumourStatus `json:"status"`
	FeeMinEUR  *float64            `json:"fee_min_eur,omitempty"`
	FeeMaxEUR  *float64            `json:"fee_max_eur,omitempty"`
	Summary    *string             `json:"summary,omitempty"`
	Confidence *float64            `json:"confidence,omitempty"`
	CreatedAt  time.Time           `json:"created_at"`
	Source     sourceView          `json:"source"`
	Article    articleView         `json:"article"`
}

func newRumourEventView(ev store.RumourEventItem) rumourEventView {
	return rumourEventView{
		ID:         ev.ID,
		Status:     ev.Status,
		FeeMinEUR:  ev.FeeMinEUR,
		FeeMaxEUR:  ev.FeeMaxEUR,
		Summary:    ev.Summary,
		Confidence: ev.Confidence,
		CreatedAt:  ev.CreatedAt,
		Source:     sourceView{ID: ev.SourceID, Name: ev.SourceName},
		Article:    articleView{ID: ev.ArticleID, URL: ev.ArticleURL, Title: ev.ArticleTitle},
	}
}

// rumourDetailView is a rumourView plus its full event timeline.
type rumourDetailView struct {
	rumourView
	Events []rumourEventView `json:"events"`
}
