package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/store"
)

// createTestRumourAndUser inserts the minimal fixtures CreateComment/
// ListComments need to FK against, returning their IDs.
func createTestRumourAndUser(t *testing.T, s *store.Store) (rumourID, userID uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	var playerID, clubID uuid.UUID
	if err := s.Pool.QueryRow(ctx, `INSERT INTO players (name) VALUES ($1) RETURNING id`,
		uniqueName("Comment Test Player")).Scan(&playerID); err != nil {
		t.Fatalf("insert test player: %v", err)
	}
	if err := s.Pool.QueryRow(ctx, `INSERT INTO clubs (name) VALUES ($1) RETURNING id`,
		uniqueName("Comment Test Club")).Scan(&clubID); err != nil {
		t.Fatalf("insert test club: %v", err)
	}
	if err := s.Pool.QueryRow(ctx, `
		INSERT INTO rumours (player_id, to_club_id, transfer_window, status)
		VALUES ($1, $2, $3, 'rumoured') RETURNING id`,
		playerID, clubID, uniqueName("comment-test-window")).Scan(&rumourID); err != nil {
		t.Fatalf("insert test rumour: %v", err)
	}

	user, err := s.UpsertUser(ctx, "google-sub-"+uuid.NewString(), "commenter@example.com", "Commenter", "")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	return rumourID, user.ID
}

func TestIntegration_CreateComment_JoinsAuthorAndRejectsUnknownRumour(t *testing.T) {
	s := newTestStore(t)
	rumourID, userID := createTestRumourAndUser(t, s)

	comment, err := s.CreateComment(context.Background(), rumourID, userID, "great signing")
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	if comment.RumourID != rumourID {
		t.Errorf("RumourID = %v, want %v", comment.RumourID, rumourID)
	}
	if comment.Author.ID != userID || comment.Author.DisplayName != "Commenter" {
		t.Errorf("Author = %+v, want id=%v display_name=Commenter", comment.Author, userID)
	}
	if comment.Body != "great signing" {
		t.Errorf("Body = %q, want %q", comment.Body, "great signing")
	}

	_, err = s.CreateComment(context.Background(), uuid.New(), userID, "orphaned comment")
	if !errors.Is(err, store.ErrRumourNotFound) {
		t.Errorf("CreateComment against a nonexistent rumour: err = %v, want ErrRumourNotFound", err)
	}
}

func TestIntegration_RumourExists(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	rumourID, _ := createTestRumourAndUser(t, s)

	exists, err := s.RumourExists(ctx, rumourID)
	if err != nil {
		t.Fatalf("RumourExists (real rumour): %v", err)
	}
	if !exists {
		t.Error("expected true for a rumour that was just inserted")
	}

	exists, err = s.RumourExists(ctx, uuid.New())
	if err != nil {
		t.Fatalf("RumourExists (random id): %v", err)
	}
	if exists {
		t.Error("expected false for a random id that was never inserted")
	}
}

func TestIntegration_ListComments_HasMoreReflectsWhetherAFurtherPageExists(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	rumourID, userID := createTestRumourAndUser(t, s)

	for i := 0; i < 3; i++ {
		if _, err := s.CreateComment(ctx, rumourID, userID, uniqueName("comment")); err != nil {
			t.Fatalf("CreateComment: %v", err)
		}
	}

	all, hasMoreAll, err := s.ListComments(ctx, rumourID, 3, 0)
	if err != nil {
		t.Fatalf("ListComments (limit covering every row): %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("got %d comments, want 3", len(all))
	}
	if hasMoreAll {
		t.Error("expected has_more=false when limit covers every row")
	}
	if all[0].CreatedAt.After(all[1].CreatedAt) || all[1].CreatedAt.After(all[2].CreatedAt) {
		t.Error("expected comments ordered oldest first")
	}

	partial, hasMorePartial, err := s.ListComments(ctx, rumourID, 2, 0)
	if err != nil {
		t.Fatalf("ListComments (limit one short): %v", err)
	}
	if len(partial) != 2 {
		t.Fatalf("got %d comments, want 2", len(partial))
	}
	if !hasMorePartial {
		t.Error("expected has_more=true when one row remains beyond the requested page")
	}
}

func TestIntegration_UpdateComment_OwnerOnlyAndMovesUpdatedAtOnRealChange(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	rumourID, ownerID := createTestRumourAndUser(t, s)
	other, err := s.UpsertUser(ctx, "google-sub-"+uuid.NewString(), "other@example.com", "Other", "")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	created, err := s.CreateComment(ctx, rumourID, ownerID, "first draft")
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}

	if _, err := s.UpdateComment(ctx, created.ID, other.ID, "hijacked"); !errors.Is(err, store.ErrCommentNotFound) {
		t.Errorf("UpdateComment by another user: err = %v, want ErrCommentNotFound", err)
	}
	if _, err := s.UpdateComment(ctx, uuid.New(), ownerID, "nothing there"); !errors.Is(err, store.ErrCommentNotFound) {
		t.Errorf("UpdateComment of an unknown id: err = %v, want ErrCommentNotFound", err)
	}

	same, err := s.UpdateComment(ctx, created.ID, ownerID, "first draft")
	if err != nil {
		t.Fatalf("UpdateComment (unchanged body): %v", err)
	}
	if !same.UpdatedAt.Equal(created.UpdatedAt) {
		t.Errorf("unchanged body moved updated_at from %v to %v; it must not read as edited", created.UpdatedAt, same.UpdatedAt)
	}

	edited, err := s.UpdateComment(ctx, created.ID, ownerID, "second draft")
	if err != nil {
		t.Fatalf("UpdateComment: %v", err)
	}
	if edited.Body != "second draft" || edited.Author.ID != ownerID {
		t.Errorf("edited = body %q author %v, want %q by %v", edited.Body, edited.Author.ID, "second draft", ownerID)
	}
	if !edited.UpdatedAt.After(created.UpdatedAt) {
		t.Errorf("updated_at = %v, want after created %v", edited.UpdatedAt, created.UpdatedAt)
	}

	listed, _, err := s.ListComments(ctx, rumourID, 10, 0)
	if err != nil {
		t.Fatalf("ListComments: %v", err)
	}
	if len(listed) != 1 || listed[0].Body != "second draft" {
		t.Errorf("ListComments = %+v, want the one edited comment", listed)
	}
}

func TestIntegration_DeleteComment_OwnerOnlySoftDeletesAndHidesFromList(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	rumourID, ownerID := createTestRumourAndUser(t, s)
	other, err := s.UpsertUser(ctx, "google-sub-"+uuid.NewString(), "other2@example.com", "Other", "")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	doomed, err := s.CreateComment(ctx, rumourID, ownerID, "delete me")
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}
	kept, err := s.CreateComment(ctx, rumourID, ownerID, "keep me")
	if err != nil {
		t.Fatalf("CreateComment: %v", err)
	}

	if err := s.DeleteComment(ctx, doomed.ID, other.ID); !errors.Is(err, store.ErrCommentNotFound) {
		t.Errorf("DeleteComment by another user: err = %v, want ErrCommentNotFound", err)
	}
	if err := s.DeleteComment(ctx, doomed.ID, ownerID); err != nil {
		t.Fatalf("DeleteComment: %v", err)
	}
	if err := s.DeleteComment(ctx, doomed.ID, ownerID); !errors.Is(err, store.ErrCommentNotFound) {
		t.Errorf("DeleteComment twice: err = %v, want ErrCommentNotFound", err)
	}
	if _, err := s.UpdateComment(ctx, doomed.ID, ownerID, "back from the dead"); !errors.Is(err, store.ErrCommentNotFound) {
		t.Errorf("UpdateComment of a deleted comment: err = %v, want ErrCommentNotFound", err)
	}

	listed, _, err := s.ListComments(ctx, rumourID, 10, 0)
	if err != nil {
		t.Fatalf("ListComments: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != kept.ID {
		t.Errorf("ListComments = %+v, want only %v", listed, kept.ID)
	}

	var deletedAt *time.Time
	if err := s.Pool.QueryRow(ctx, `SELECT deleted_at FROM comments WHERE id = $1`, doomed.ID).Scan(&deletedAt); err != nil {
		t.Fatalf("read deleted row: %v", err)
	}
	if deletedAt == nil {
		t.Error("deleted comment's row has deleted_at NULL; want a soft delete that keeps the row")
	}
}
