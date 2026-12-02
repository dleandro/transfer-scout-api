package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/auth"
	"github.com/dleandro/transfer-scout-api/internal/models"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

func TestValidateCommentBody(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{name: "valid body passes through trimmed", body: "  hello  ", want: "hello"},
		{name: "empty is an error", body: "", wantErr: true},
		{name: "whitespace-only is an error", body: "   ", wantErr: true},
		{name: "exactly 2000 chars is valid", body: repeatChar("a", 2000), want: repeatChar("a", 2000)},
		{name: "2001 chars is an error", body: repeatChar("a", 2001), wantErr: true},
		// "é" is 2 bytes but 1 rune — 2000 of them is a legitimate
		// 2000-character comment that the DB's char_length() CHECK
		// accepts, but len() in bytes would wrongly reject at 4000.
		{name: "2000 multibyte chars is valid (runes, not bytes)", body: repeatChar("é", 2000), want: repeatChar("é", 2000)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateCommentBody(tc.body)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got none (value %q)", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func repeatChar(s string, n int) string {
	return string(bytes.Repeat([]byte(s), n))
}

func TestHandleCreateComment_Success(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	created := &models.Comment{
		ID:       uuid.New(),
		RumourID: rumourID,
		Author:   models.Author{ID: userID, DisplayName: "Alice"},
		Body:     "great signing",
	}
	fs := &fakeStore{createdComment: created}
	srv := NewServer(fs, "test-secret", nil)

	token, err := auth.IssueToken(userID, "test-secret", time.Hour)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	body, _ := json.Marshal(map[string]string{"body": "great signing"})
	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/comments", bytes.NewReader(body)), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)

	// Route through the real middleware chain so RequireAuth actually
	// populates the context, rather than calling the handler directly.
	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleCreateComment)).ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusCreated, w.Body.String())
	}
	if fs.gotCommentUserID != userID {
		t.Errorf("store called with user id %v, want %v", fs.gotCommentUserID, userID)
	}
	if fs.gotCommentBody != "great signing" {
		t.Errorf("store called with body %q, want %q", fs.gotCommentBody, "great signing")
	}
}

// TestHandleCreateComment_OversizedBodyReturns400 pads the request with
// an ignored extra field so the payload exceeds the 64 KiB cap while the
// actual "body" field stays well within the comment length limit —
// otherwise the existing length validation alone would already 400 it,
// masking whether the body-size cap did anything.
func TestHandleCreateComment_OversizedBodyReturns400(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{createdComment: &models.Comment{ID: uuid.New(), RumourID: rumourID}}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	oversized, _ := json.Marshal(map[string]string{
		"body":    "hello",
		"padding": strings.Repeat("a", 100*1024),
	})
	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/comments", bytes.NewReader(oversized)), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)

	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleCreateComment)).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d, body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestHandleCreateComment_NoTokenReturns401(t *testing.T) {
	rumourID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	body, _ := json.Marshal(map[string]string{"body": "hi"})
	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/comments", bytes.NewReader(body)), "id", rumourID.String())

	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleCreateComment)).ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleCreateComment_EmptyBodyReturns400(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	body, _ := json.Marshal(map[string]string{"body": "   "})
	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/comments", bytes.NewReader(body)), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)

	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleCreateComment)).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleCreateComment_RumourNotFoundReturns404(t *testing.T) {
	rumourID := uuid.New()
	userID := uuid.New()
	fs := &fakeStore{createCommentErr: store.ErrRumourNotFound}
	srv := NewServer(fs, "test-secret", nil)

	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	body, _ := json.Marshal(map[string]string{"body": "hello"})
	req := withURLParam(httptest.NewRequest(http.MethodPost, "/api/v1/rumours/"+rumourID.String()+"/comments", bytes.NewReader(body)), "id", rumourID.String())
	req.Header.Set("Authorization", "Bearer "+token)

	w := httptest.NewRecorder()
	auth.RequireAuth("test-secret")(http.HandlerFunc(srv.handleCreateComment)).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestHandleListComments_Success(t *testing.T) {
	rumourID := uuid.New()
	fs := &fakeStore{
		rumourExists:    true,
		comments:        []models.Comment{{ID: uuid.New(), RumourID: rumourID, Body: "hi"}},
		commentsHasMore: true,
	}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodGet, "/api/v1/rumours/"+rumourID.String()+"/comments", nil), "id", rumourID.String())
	w := httptest.NewRecorder()
	srv.handleListComments(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	if fs.gotID != rumourID {
		t.Errorf("store called with rumour id %v, want %v", fs.gotID, rumourID)
	}
}

func TestHandleListComments_RumourNotFoundReturns404(t *testing.T) {
	rumourID := uuid.New()
	fs := &fakeStore{rumourExists: false}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodGet, "/api/v1/rumours/"+rumourID.String()+"/comments", nil), "id", rumourID.String())
	w := httptest.NewRecorder()
	srv.handleListComments(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestHandleListComments_MalformedRumourIDReturns400(t *testing.T) {
	fs := &fakeStore{}
	srv := NewServer(fs, "test-secret", nil)

	req := withURLParam(httptest.NewRequest(http.MethodGet, "/api/v1/rumours/not-a-uuid/comments", nil), "id", "not-a-uuid")
	w := httptest.NewRecorder()
	srv.handleListComments(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleUpdateAndDeleteComment(t *testing.T) {
	commentID, userID := uuid.New(), uuid.New()
	token, err := auth.IssueToken(userID, "test-secret", time.Hour)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	cases := []struct {
		name     string
		method   string
		id       string
		body     string
		storeErr error
		want     int
		wantBody string
	}{
		{name: "edit", method: http.MethodPatch, body: `{"body":"  fixed typo  "}`, want: http.StatusOK, wantBody: "fixed typo"},
		{name: "edit someone else's", method: http.MethodPatch, body: `{"body":"x"}`, storeErr: store.ErrCommentNotFound, want: http.StatusNotFound},
		{name: "edit store failure", method: http.MethodPatch, body: `{"body":"x"}`, storeErr: errors.New("boom"), want: http.StatusInternalServerError},
		{name: "edit to empty", method: http.MethodPatch, body: `{"body":"   "}`, want: http.StatusBadRequest},
		{name: "edit past the limit", method: http.MethodPatch, body: `{"body":"` + repeatChar("a", 2001) + `"}`, want: http.StatusBadRequest},
		{name: "edit malformed json", method: http.MethodPatch, body: `{`, want: http.StatusBadRequest},
		{name: "edit malformed id", method: http.MethodPatch, id: "nope", body: `{"body":"x"}`, want: http.StatusBadRequest},
		{name: "delete", method: http.MethodDelete, want: http.StatusNoContent},
		{name: "delete someone else's", method: http.MethodDelete, storeErr: store.ErrCommentNotFound, want: http.StatusNotFound},
		{name: "delete store failure", method: http.MethodDelete, storeErr: errors.New("boom"), want: http.StatusInternalServerError},
		{name: "delete malformed id", method: http.MethodDelete, id: "nope", want: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := &fakeStore{updateCommentErr: tc.storeErr, deleteCommentErr: tc.storeErr}
			if tc.storeErr == nil {
				fs.updatedComment = &models.Comment{ID: commentID, Body: "fixed typo"}
			}
			srv := NewServer(fs, "test-secret", nil)
			id := commentID.String()
			if tc.id != "" {
				id = tc.id
			}
			req := httptest.NewRequest(tc.method, "/api/v1/comments/"+id, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			srv.Router().ServeHTTP(w, req)

			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d, body=%s", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusOK || tc.want == http.StatusNoContent {
				if fs.gotCommentID != commentID || fs.gotCommentUserID != userID {
					t.Errorf("store called with comment=%v user=%v, want comment=%v user=%v (caller from the token)",
						fs.gotCommentID, fs.gotCommentUserID, commentID, userID)
				}
			}
			if tc.wantBody != "" {
				if fs.gotCommentBody != tc.wantBody {
					t.Errorf("store got body %q, want trimmed %q", fs.gotCommentBody, tc.wantBody)
				}
				var got models.Comment
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Body != tc.wantBody {
					t.Errorf("response = %s (err %v), want the updated comment", w.Body.String(), err)
				}
			}
		})
	}
}

func TestRouter_CommentMutationsRequireAuth(t *testing.T) {
	srv := NewServer(&fakeStore{}, "test-secret", nil)
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		w := httptest.NewRecorder()
		srv.Router().ServeHTTP(w, httptest.NewRequest(method, "/api/v1/comments/"+uuid.NewString(), strings.NewReader(`{"body":"x"}`)))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s /comments/{id} without a token: status = %d, want %d", method, w.Code, http.StatusUnauthorized)
		}
	}
}
