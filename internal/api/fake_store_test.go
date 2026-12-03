package api

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/models"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

// fakeStore implements Store for tests, without a real Postgres
// connection — mirrors the fake-backed pattern used in internal/ingest.
type fakeStore struct {
	rumours []store.RumourFeedItem
	hasMore bool
	listErr error

	rumour *store.RumourFeedItem
	events []store.RumourEventItem
	getErr error

	pingErr error

	user          *models.User
	upsertUserErr error

	rumourExists    bool
	rumourExistsErr error

	comments         []models.Comment
	commentsHasMore  bool
	listCommentsErr  error
	createdComment   *models.Comment
	createCommentErr error
	updatedComment   *models.Comment
	updateCommentErr error
	deleteCommentErr error

	clubs      []store.ClubFeedItem
	clubsErr   error
	players    []models.Player
	playersErr error
	leagues    []store.LeagueFeedItem
	leaguesErr error

	likeRumourErr   error
	unlikeRumourErr error
	dislikeErr      error
	undislikeErr    error

	followClubErr   error
	unfollowClubErr error

	// captured args, so tests can assert what the handler actually passed
	// through to the store (e.g. clamped pagination values).
	gotLimit, gotOffset                          int
	gotFilter                                    store.RumourFilter
	listRumoursCalled                            bool
	gotViewerID                                  *uuid.UUID
	gotClubsViewerID                             *uuid.UUID
	gotClubsLeagueID                             *uuid.UUID
	gotID                                        uuid.UUID
	gotCommentBody                               string
	gotLeaguesViewerID                           *uuid.UUID
	gotFollowLeagueUserID, gotFollowLeagueID     uuid.UUID
	gotUnfollowLeagueUserID, gotUnfollowLeagueID uuid.UUID
	followLeagueErr, unfollowLeagueErr           error
	gotCommentID                                 uuid.UUID
	gotCommentUserID                             uuid.UUID
	gotCommentsLimit, gotCommentsOffset          int
	gotLikeRumourID, gotLikeUserID               uuid.UUID
	gotUnlikeRumourID, gotUnlikeUserID           uuid.UUID
	gotDislikeRumourID, gotDislikeUserID         uuid.UUID
	gotUndislikeRumourID, gotUndislikeUserID     uuid.UUID
	gotFollowClubID, gotFollowUserID             uuid.UUID
	gotUnfollowClubID, gotUnfollowUserID         uuid.UUID

	appliedEvents  []store.SubscriptionEvent
	applyEventErr  error
	entitlement    store.Entitlement
	entitlementErr error
}

func (f *fakeStore) ApplySubscriptionEvent(_ context.Context, e store.SubscriptionEvent) error {
	if f.applyEventErr != nil {
		return f.applyEventErr
	}
	f.appliedEvents = append(f.appliedEvents, e)
	return nil
}

func (f *fakeStore) GetEntitlement(_ context.Context, userID uuid.UUID) (store.Entitlement, error) {
	f.gotID = userID
	return f.entitlement, f.entitlementErr
}

var errStoreUnavailable = errors.New("store: unavailable")

func (f *fakeStore) ListRumours(ctx context.Context, limit, offset int, filter store.RumourFilter, viewerID *uuid.UUID) ([]store.RumourFeedItem, bool, error) {
	f.listRumoursCalled = true
	f.gotLimit, f.gotOffset, f.gotFilter, f.gotViewerID = limit, offset, filter, viewerID
	if f.listErr != nil {
		return nil, false, f.listErr
	}
	return f.rumours, f.hasMore, nil
}

func (f *fakeStore) ListClubs(ctx context.Context, viewerID, leagueID *uuid.UUID) ([]store.ClubFeedItem, error) {
	f.gotClubsViewerID, f.gotClubsLeagueID = viewerID, leagueID
	if f.clubsErr != nil {
		return nil, f.clubsErr
	}
	return f.clubs, nil
}

func (f *fakeStore) ListPlayers(ctx context.Context) ([]models.Player, error) {
	if f.playersErr != nil {
		return nil, f.playersErr
	}
	return f.players, nil
}

func (f *fakeStore) ListLeagues(ctx context.Context, viewerID *uuid.UUID) ([]store.LeagueFeedItem, error) {
	f.gotLeaguesViewerID = viewerID
	if f.leaguesErr != nil {
		return nil, f.leaguesErr
	}
	return f.leagues, nil
}

func (f *fakeStore) GetRumourByID(ctx context.Context, id uuid.UUID, viewerID *uuid.UUID) (*store.RumourFeedItem, []store.RumourEventItem, error) {
	f.gotID, f.gotViewerID = id, viewerID
	if f.getErr != nil {
		return nil, nil, f.getErr
	}
	return f.rumour, f.events, nil
}

func (f *fakeStore) Ping(ctx context.Context) error {
	return f.pingErr
}

func (f *fakeStore) UpsertUser(ctx context.Context, googleSub, email, displayName, avatarURL string) (*models.User, error) {
	if f.upsertUserErr != nil {
		return nil, f.upsertUserErr
	}
	return f.user, nil
}

func (f *fakeStore) RumourExists(ctx context.Context, id uuid.UUID) (bool, error) {
	if f.rumourExistsErr != nil {
		return false, f.rumourExistsErr
	}
	return f.rumourExists, nil
}

func (f *fakeStore) UpdateComment(ctx context.Context, commentID, userID uuid.UUID, body string) (*models.Comment, error) {
	f.gotCommentID, f.gotCommentUserID, f.gotCommentBody = commentID, userID, body
	return f.updatedComment, f.updateCommentErr
}

func (f *fakeStore) DeleteComment(ctx context.Context, commentID, userID uuid.UUID) error {
	f.gotCommentID, f.gotCommentUserID = commentID, userID
	return f.deleteCommentErr
}

func (f *fakeStore) CreateComment(ctx context.Context, rumourID, userID uuid.UUID, body string) (*models.Comment, error) {
	f.gotID, f.gotCommentUserID, f.gotCommentBody = rumourID, userID, body
	if f.createCommentErr != nil {
		return nil, f.createCommentErr
	}
	return f.createdComment, nil
}

func (f *fakeStore) ListComments(ctx context.Context, rumourID uuid.UUID, limit, offset int) ([]models.Comment, bool, error) {
	f.gotID, f.gotCommentsLimit, f.gotCommentsOffset = rumourID, limit, offset
	if f.listCommentsErr != nil {
		return nil, false, f.listCommentsErr
	}
	return f.comments, f.commentsHasMore, nil
}

func (f *fakeStore) LikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error {
	f.gotLikeRumourID, f.gotLikeUserID = rumourID, userID
	return f.likeRumourErr
}

func (f *fakeStore) UnlikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error {
	f.gotUnlikeRumourID, f.gotUnlikeUserID = rumourID, userID
	return f.unlikeRumourErr
}

func (f *fakeStore) DislikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error {
	f.gotDislikeRumourID, f.gotDislikeUserID = rumourID, userID
	return f.dislikeErr
}

func (f *fakeStore) UndislikeRumour(ctx context.Context, rumourID, userID uuid.UUID) error {
	f.gotUndislikeRumourID, f.gotUndislikeUserID = rumourID, userID
	return f.undislikeErr
}

func (f *fakeStore) FollowLeague(ctx context.Context, userID, leagueID uuid.UUID) error {
	f.gotFollowLeagueUserID, f.gotFollowLeagueID = userID, leagueID
	return f.followLeagueErr
}

func (f *fakeStore) UnfollowLeague(ctx context.Context, userID, leagueID uuid.UUID) error {
	f.gotUnfollowLeagueUserID, f.gotUnfollowLeagueID = userID, leagueID
	return f.unfollowLeagueErr
}

func (f *fakeStore) FollowClub(ctx context.Context, userID, clubID uuid.UUID) error {
	f.gotFollowUserID, f.gotFollowClubID = userID, clubID
	return f.followClubErr
}

func (f *fakeStore) UnfollowClub(ctx context.Context, userID, clubID uuid.UUID) error {
	f.gotUnfollowUserID, f.gotUnfollowClubID = userID, clubID
	return f.unfollowClubErr
}
