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

func TestHandleLikeRumour_Success(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, err := auth.IssueToken(userID, "test-secret", time.Hour)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/like", nil), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)

	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleLikeRumour)).ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusNoContent, w.Body.String())
	}
	if fs.gotLikeRumourID != rumourID || fs.gotLikeUserID != userID {
		t.Errorf("store called with rumour=%v user=%v, want rumour=%v user=%v",
			fs.gotLikeRumourID, fs.gotLikeUserID, rumourID, userID)
	}
}

func TestHandleLikeRumour_IsIdempotent(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)

	for i := 0; i < 2; i++ {
		req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/like", nil), "id", rumourID.String())
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleLikeRumour)).ServeHTTP(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("like #%d: status = %d, want %d", i+1, w.Code, http.StatusNoContent)
		}
	}
}

func TestHandleLikeRumour_NoTokenReturns401(t *testing.T) {
	rumourID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/like", nil), "id", rumourID.String())
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleLikeRumour)).ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleLikeRumour_UnknownRumourReturns404(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{likeRumourErr: store.ErrRumourNotFound}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/like", nil), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleLikeRumour)).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestHandleLikeRumour_MalformedRumourIDReturns400(t *testing.T) {
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/not-a-uuid/like", nil), "id", "not-a-uuid")
	w := httptest.NewRecorder()
	srv.handleLikeRumour(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleUnlikeRumour_Success(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, err := auth.IssueToken(userID, "test-secret", time.Hour)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/rumours/"+rumourID.String()+"/like", nil), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)

	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleUnlikeRumour)).ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusNoContent, w.Body.String())
	}
	if fs.gotUnlikeRumourID != rumourID || fs.gotUnlikeUserID != userID {
		t.Errorf("store called with rumour=%v user=%v, want rumour=%v user=%v",
			fs.gotUnlikeRumourID, fs.gotUnlikeUserID, rumourID, userID)
	}
}

func TestHandleUnlikeRumour_NeverLikedIsStillNoContent(t *testing.T) {
	// UnlikeRumour is idempotent at the store layer (see
	// internal/store/likes.go) — the handler doesn't add its own
	// "was it liked" branch on top, so unliking something never liked
	// still returns 204, not an error.
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/rumours/"+rumourID.String()+"/like", nil), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleUnlikeRumour)).ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}
}

func TestHandleUnlikeRumour_NoTokenReturns401(t *testing.T) {
	rumourID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/rumours/"+rumourID.String()+"/like", nil), "id", rumourID.String())
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleUnlikeRumour)).ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleUnlikeRumour_UnknownRumourReturns404(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{unlikeRumourErr: store.ErrRumourNotFound}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/rumours/"+rumourID.String()+"/like", nil), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleUnlikeRumour)).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestHandleUnlikeRumour_MalformedRumourIDReturns400(t *testing.T) {
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodDelete, "/api/v1/rumours/not-a-uuid/like", nil), "id", "not-a-uuid")
	w := httptest.NewRecorder()
	srv.handleUnlikeRumour(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleDislikeRoutes(t *testing.T) {
	type route struct {
		name    string
		method  string
		handler func(*Server) http.HandlerFunc
		got     func(*fakeStore) (uuid.UUID, uuid.UUID)
		failOn  func(*fakeStore, error)
	}
	routes := []route{
		{
			name: "dislike", method: http.MethodPost,
			handler: func(s *Server) http.HandlerFunc { return s.handleDislikeRumour },
			got:     func(f *fakeStore) (uuid.UUID, uuid.UUID) { return f.gotDislikeRumourID, f.gotDislikeUserID },
			failOn:  func(f *fakeStore, err error) { f.dislikeErr = err },
		},
		{
			name: "undislike", method: http.MethodDelete,
			handler: func(s *Server) http.HandlerFunc { return s.handleUndislikeRumour },
			got:     func(f *fakeStore) (uuid.UUID, uuid.UUID) { return f.gotUndislikeRumourID, f.gotUndislikeUserID },
			failOn:  func(f *fakeStore, err error) { f.undislikeErr = err },
		},
	}
	cases := []struct {
		name     string
		storeErr error
		id       string
		noToken  bool
		want     int
	}{
		{name: "success", want: http.StatusNoContent},
		{name: "unknown rumour", storeErr: store.ErrRumourNotFound, want: http.StatusNotFound},
		{name: "store failure", storeErr: errors.New("boom"), want: http.StatusInternalServerError},
		{name: "malformed id", id: "not-a-uuid", want: http.StatusBadRequest},
		{name: "no token", noToken: true, want: http.StatusUnauthorized},
	}
	for _, rt := range routes {
		for _, tc := range cases {
			t.Run(rt.name+"/"+tc.name, func(t *testing.T) {
				rumourID, userID := uuid.New(), uuid.New()
				id := rumourID.String()
				if tc.id != "" {
					id = tc.id
				}
				fs := &fakeStore{}
				rt.failOn(fs, tc.storeErr)
				srv := NewServer(fs, "test-secret", nil)

				req := withURLParam(httptest.NewRequest(rt.method, "/api/v1/rumours/"+id+"/dislike", nil), "id", id)
				if !tc.noToken {
					token, err := auth.IssueToken(userID, "test-secret", time.Hour)
					if err != nil {
						t.Fatalf("IssueToken: %v", err)
					}
					req.Header.Set("Authorization", "Bearer "+token)
				}
				w := httptest.NewRecorder()
				auth.RequireAuth("test-secret")(rt.handler(srv)).ServeHTTP(w, req)

				if w.Code != tc.want {
					t.Fatalf("status = %d, want %d, body=%s", w.Code, tc.want, w.Body.String())
				}
				if tc.want == http.StatusNoContent {
					if gotRumour, gotUser := rt.got(fs); gotRumour != rumourID || gotUser != userID {
						t.Errorf("store called with rumour=%v user=%v, want rumour=%v user=%v", gotRumour, gotUser, rumourID, userID)
					}
				}
			})
		}
	}
}

// TestRouter_DislikeRoutesAreMountedBehindAuth goes through Router(): an
// unmounted route would answer 404/405 rather than RequireAuth's 401.
func TestRouter_DislikeRoutesAreMountedBehindAuth(t *testing.T) {
	srv := NewServer(&fakeStore{}, "test-secret", nil)
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		w := httptest.NewRecorder()
		srv.Router().ServeHTTP(w, httptest.NewRequest(method, "/api/v1/rumours/"+uuid.NewString()+"/dislike", nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s /dislike without a token: status = %d, want %d", method, w.Code, http.StatusUnauthorized)
		}
	}
}
