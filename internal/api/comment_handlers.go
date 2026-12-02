package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/auth"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

const (
	// defaultCommentsLimit is used when the `limit` query param is absent.
	defaultCommentsLimit = 20
	// maxCommentsLimit caps `limit` regardless of what the client asks for.
	maxCommentsLimit = 100

	minCommentBodyLength = 1
	maxCommentBodyLength = 2000
)

// validateCommentBody trims whitespace and enforces the same length rule
// as the comments table's CHECK constraint, so a violation returns a
// clean 400 with a specific message before ever reaching the database.
func validateCommentBody(raw string) (string, error) {
	body := strings.TrimSpace(raw)
	length := utf8.RuneCountInString(body)
	if length < minCommentBodyLength {
		return "", errors.New("body must not be empty")
	}
	if length > maxCommentBodyLength {
		return "", errors.New("body must be at most 2000 characters")
	}
	return body, nil
}

// decodeCommentBody reads and validates a {"body": "..."} request. On
// failure it has already written the 400 and returns ok=false. Creating and
// editing share it, so an edit cannot get around creation's limits.
func decodeCommentBody(w http.ResponseWriter, r *http.Request) (body string, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

	var reqBody struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return "", false
	}

	body, err := validateCommentBody(reqBody.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return "", false
	}
	return body, true
}

// handleCreateComment requires authentication (see auth.RequireAuth in
// Router). The rumour id comes from the URL, the author from the
// authenticated request context — never from the request body.
func (s *Server) handleCreateComment(w http.ResponseWriter, r *http.Request) {
	rumourID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid rumour id", http.StatusBadRequest)
		return
	}

	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		// Unreachable in practice: this handler is only ever mounted
		// behind auth.RequireAuth, which already 401s before this runs.
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	commentBody, ok := decodeCommentBody(w, r)
	if !ok {
		return
	}

	comment, err := s.store.CreateComment(r.Context(), rumourID, userID, commentBody)
	if err != nil {
		if errors.Is(err, store.ErrRumourNotFound) {
			http.Error(w, "rumour not found", http.StatusNotFound)
			return
		}
		http.Error(w, "failed to create comment", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusCreated, comment)
}

// handleListComments is public — no auth required to read comments, only
// to post them.
//
// Query params: limit/offset, same absent-default/invalid-400/
// out-of-range-clamped convention as handleListRumours's parseIntParam.
func (s *Server) handleListComments(w http.ResponseWriter, r *http.Request) {
	rumourID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid rumour id", http.StatusBadRequest)
		return
	}

	limit, err := parseIntParam(r, "limit", defaultCommentsLimit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	switch {
	case limit < 1:
		limit = 1
	case limit > maxCommentsLimit:
		limit = maxCommentsLimit
	}

	offset, err := parseIntParam(r, "offset", 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if offset < 0 {
		offset = 0
	}

	exists, err := s.store.RumourExists(r.Context(), rumourID)
	if err != nil {
		http.Error(w, "failed to look up rumour", http.StatusInternalServerError)
		return
	}
	if !exists {
		http.Error(w, "rumour not found", http.StatusNotFound)
		return
	}

	comments, hasMore, err := s.store.ListComments(r.Context(), rumourID, limit, offset)
	if err != nil {
		http.Error(w, "failed to list comments", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"comments": comments,
		"has_more": hasMore,
	})
}

// commentAndCaller parses the {id} comment URL param and the authenticated
// caller. On failure it has already written the response.
func commentAndCaller(w http.ResponseWriter, r *http.Request) (commentID, userID uuid.UUID, ok bool) {
	commentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid comment id", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, false
	}
	userID, ok = auth.UserIDFromContext(r.Context())
	if !ok {
		// Unreachable in practice: mounted behind auth.RequireAuth.
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return uuid.Nil, uuid.Nil, false
	}
	return commentID, userID, true
}

// handleUpdateComment requires authentication. It replaces the body of the
// caller's own comment, with the same validation as creation, and returns
// the updated comment. Someone else's comment answers 404, not 403 (see
// store.ErrCommentNotFound).
func (s *Server) handleUpdateComment(w http.ResponseWriter, r *http.Request) {
	commentID, userID, ok := commentAndCaller(w, r)
	if !ok {
		return
	}
	body, ok := decodeCommentBody(w, r)
	if !ok {
		return
	}

	comment, err := s.store.UpdateComment(r.Context(), commentID, userID, body)
	if err != nil {
		if errors.Is(err, store.ErrCommentNotFound) {
			http.Error(w, "comment not found", http.StatusNotFound)
			return
		}
		http.Error(w, "failed to update comment", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, comment)
}

// handleDeleteComment requires authentication. It soft-deletes the
// caller's own comment and answers 204. Someone else's comment answers 404.
func (s *Server) handleDeleteComment(w http.ResponseWriter, r *http.Request) {
	commentID, userID, ok := commentAndCaller(w, r)
	if !ok {
		return
	}

	if err := s.store.DeleteComment(r.Context(), commentID, userID); err != nil {
		if errors.Is(err, store.ErrCommentNotFound) {
			http.Error(w, "comment not found", http.StatusNotFound)
			return
		}
		http.Error(w, "failed to delete comment", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
