package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/auth"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

// The four reaction handlers all require authentication (see
// auth.RequireAuth in Router) and are idempotent: repeating a reaction, or
// removing one that is not there, still returns 204. Liking a disliked rumour
// (or the reverse) switches the caller's reaction; see store.react.

func (s *Server) handleLikeRumour(w http.ResponseWriter, r *http.Request) {
	s.handleReaction(w, r, s.store.LikeRumour, "failed to like rumour")
}

func (s *Server) handleUnlikeRumour(w http.ResponseWriter, r *http.Request) {
	s.handleReaction(w, r, s.store.UnlikeRumour, "failed to unlike rumour")
}

func (s *Server) handleDislikeRumour(w http.ResponseWriter, r *http.Request) {
	s.handleReaction(w, r, s.store.DislikeRumour, "failed to dislike rumour")
}

func (s *Server) handleUndislikeRumour(w http.ResponseWriter, r *http.Request) {
	s.handleReaction(w, r, s.store.UndislikeRumour, "failed to undislike rumour")
}

func (s *Server) handleReaction(w http.ResponseWriter, r *http.Request,
	apply func(ctx context.Context, rumourID, userID uuid.UUID) error, failure string) {
	rumourID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid rumour id", http.StatusBadRequest)
		return
	}

	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		// Unreachable in practice: these handlers are only ever mounted
		// behind auth.RequireAuth, which already 401s before this runs.
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if err := apply(r.Context(), rumourID, userID); err != nil {
		if errors.Is(err, store.ErrRumourNotFound) {
			http.Error(w, "rumour not found", http.StatusNotFound)
			return
		}
		http.Error(w, failure, http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
