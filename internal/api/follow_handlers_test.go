package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/auth"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

func TestHandleFollowClub_Success(t *testing.T) {
	clubID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, err := auth.IssueToken(userID, "test-secret", time.Hour)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/clubs/"+clubID.String()+"/follow", nil), "id", clubID.String())
	req.Header.Set("Authorization", "Bearer "+token)

	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleFollowClub)).ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusNoContent, w.Body.String())
	}
	if fs.gotFollowClubID != clubID || fs.gotFollowUserID != userID {
		t.Errorf("store called with club=%v user=%v, want club=%v user=%v",
			fs.gotFollowClubID, fs.gotFollowUserID, clubID, userID)
	}
}

func TestHandleFollowClub_IsIdempotent(t *testing.T) {
	clubID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)

	for i := 0; i < 2; i++ {
		req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/clubs/"+clubID.String()+"/follow", nil), "id", clubID.String())
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleFollowClub)).ServeHTTP(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("follow #%d: status = %d, want %d", i+1, w.Code, http.StatusNoContent)
		}
	}
}

func TestHandleFollowClub_NoTokenReturns401(t *testing.T) {
	clubID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/clubs/"+clubID.String()+"/follow", nil), "id", clubID.String())
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleFollowClub)).ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleFollowClub_UnknownClubReturns404(t *testing.T) {
	clubID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{followClubErr: store.ErrClubNotFound}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/clubs/"+clubID.String()+"/follow", nil), "id", clubID.String())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleFollowClub)).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestHandleFollowClub_MalformedClubIDReturns400(t *testing.T) {
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/clubs/not-a-uuid/follow", nil), "id", "not-a-uuid")
	w := httptest.NewRecorder()
	srv.handleFollowClub(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleUnfollowClub_Success(t *testing.T) {
	clubID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, err := auth.IssueToken(userID, "test-secret", time.Hour)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/clubs/"+clubID.String()+"/follow", nil), "id", clubID.String())
	req.Header.Set("Authorization", "Bearer "+token)

	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleUnfollowClub)).ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusNoContent, w.Body.String())
	}
	if fs.gotUnfollowClubID != clubID || fs.gotUnfollowUserID != userID {
		t.Errorf("store called with club=%v user=%v, want club=%v user=%v",
			fs.gotUnfollowClubID, fs.gotUnfollowUserID, clubID, userID)
	}
}

func TestHandleUnfollowClub_NeverFollowedIsStillNoContent(t *testing.T) {
	// UnfollowClub is idempotent at the store layer (see
	// internal/store/follows.go) — the handler doesn't add its own
	// "was it followed" branch on top, so unfollowing something never
	// followed still returns 204, not an error.
	clubID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/clubs/"+clubID.String()+"/follow", nil), "id", clubID.String())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleUnfollowClub)).ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
}

func TestHandleUnfollowClub_NoTokenReturns401(t *testing.T) {
	clubID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/clubs/"+clubID.String()+"/follow", nil), "id", clubID.String())
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleUnfollowClub)).ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleUnfollowClub_UnknownClubReturns404(t *testing.T) {
	clubID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{unfollowClubErr: store.ErrClubNotFound}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/clubs/"+clubID.String()+"/follow", nil), "id", clubID.String())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleUnfollowClub)).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestHandleUnfollowClub_MalformedClubIDReturns400(t *testing.T) {
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/clubs/not-a-uuid/follow", nil), "id", "not-a-uuid")
	w := httptest.NewRecorder()
	srv.handleUnfollowClub(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleLeagueFollowRoutes(t *testing.T) {
	cases := []struct {
		name     string
		method   string
		id       string
		noToken  bool
		storeErr error
		want     int
	}{
		{name: "follow", method: http.MethodPost, want: http.StatusNoContent},
		{name: "unfollow", method: http.MethodDelete, want: http.StatusNoContent},
		{name: "follow unknown league", method: http.MethodPost, storeErr: store.ErrLeagueNotFound, want: http.StatusNotFound},
		{name: "unfollow unknown league", method: http.MethodDelete, storeErr: store.ErrLeagueNotFound, want: http.StatusNotFound},
		{name: "follow store failure", method: http.MethodPost, storeErr: errors.New("boom"), want: http.StatusInternalServerError},
		{name: "malformed id", method: http.MethodPost, id: "nope", want: http.StatusBadRequest},
		{name: "follow without a token", method: http.MethodPost, noToken: true, want: http.StatusUnauthorized},
		{name: "unfollow without a token", method: http.MethodDelete, noToken: true, want: http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			leagueID, userID := uuid.New(), uuid.New()
			fs := &fakeStore{followLeagueErr: tc.storeErr, unfollowLeagueErr: tc.storeErr}
			srv := NewServer(fs, "test-secret", nil)
			id := leagueID.String()
			if tc.id != "" {
				id = tc.id
			}
			req := httptest.NewRequest(tc.method, "/api/v1/leagues/"+id+"/follow", nil)
			if !tc.noToken {
				token, err := auth.IssueToken(userID, "test-secret", time.Hour)
				if err != nil {
					t.Fatalf("IssueToken: %v", err)
				}
				req.Header.Set("Authorization", "Bearer "+token)
			}
			w := httptest.NewRecorder()
			srv.Router().ServeHTTP(w, req)

			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d, body=%s", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusNoContent {
				gotUser, gotLeague := fs.gotFollowLeagueUserID, fs.gotFollowLeagueID
				if tc.method == http.MethodDelete {
					gotUser, gotLeague = fs.gotUnfollowLeagueUserID, fs.gotUnfollowLeagueID
				}
				if gotUser != userID || gotLeague != leagueID {
					t.Errorf("store called with user=%v league=%v, want user=%v league=%v", gotUser, gotLeague, userID, leagueID)
				}
			}
		})
	}
}

func TestHandleListLeagues_PassesTheRecognisedViewer(t *testing.T) {
	userID := uuid.New()
	token, err := auth.IssueToken(userID, "test-secret", time.Hour)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/leagues", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	srv.Router().ServeHTTP(httptest.NewRecorder(), req)
	if fs.gotLeaguesViewerID == nil || *fs.gotLeaguesViewerID != userID {
		t.Errorf("ListLeagues viewer = %v, want %v from the token", fs.gotLeaguesViewerID, userID)
	}

	fs = &fakeStore{}
	srv = NewServer(fs, "test-secret", nil)
	srv.Router().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/leagues", nil))
	if fs.gotLeaguesViewerID != nil {
		t.Errorf("ListLeagues viewer = %v for an anonymous request, want nil", *fs.gotLeaguesViewerID)
	}
}
