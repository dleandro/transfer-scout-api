package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/store"
)

var subBase = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

func createSubUser(t *testing.T, s *store.Store) uuid.UUID {
	t.Helper()
	u, err := s.UpsertUser(context.Background(), "google-sub-"+uuid.NewString(), "sub@example.com", "Sub User", "")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	return u.ID
}

func subEvent(subID string, userID uuid.UUID, status string, at time.Time) store.SubscriptionEvent {
	end := at.AddDate(0, 1, 0)
	return store.SubscriptionEvent{
		SubscriptionID: subID, UserID: userID, CustomerID: "ctm_" + subID,
		Status: status, CurrentPeriodEnd: &end, OccurredAt: at,
	}
}

func entitlement(t *testing.T, s *store.Store, userID uuid.UUID) store.Entitlement {
	t.Helper()
	e, err := s.GetEntitlement(context.Background(), userID)
	if err != nil {
		t.Fatalf("GetEntitlement: %v", err)
	}
	return e
}

func TestIntegration_GetEntitlement_NeverSubscribed(t *testing.T) {
	s := newTestStore(t)
	e := entitlement(t, s, createSubUser(t, s))
	if e.Premium || e.Status != nil || e.CustomerID != nil {
		t.Errorf("entitlement = %+v, want zero", e)
	}
}

func TestIntegration_ApplySubscriptionEvent_StatusesGrantPremium(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for status, want := range map[string]bool{
		"active": true, "trialing": true, "past_due": true,
		"canceled": false, "paused": false,
	} {
		userID := createSubUser(t, s)
		if err := s.ApplySubscriptionEvent(ctx, subEvent("sub_"+uuid.NewString(), userID, status, subBase)); err != nil {
			t.Fatalf("%s: apply: %v", status, err)
		}
		e := entitlement(t, s, userID)
		if e.Premium != want || e.Status == nil || *e.Status != status {
			t.Errorf("%s: premium = %v status = %v, want premium %v", status, e.Premium, e.Status, want)
		}
	}
}

// Paddle does not guarantee delivery order: an older event arriving after a
// newer one must not roll the subscription back.
func TestIntegration_ApplySubscriptionEvent_IgnoresOlderEvents(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	userID := createSubUser(t, s)
	subID := "sub_" + uuid.NewString()

	if err := s.ApplySubscriptionEvent(ctx, subEvent(subID, userID, "canceled", subBase.Add(time.Hour))); err != nil {
		t.Fatalf("apply newer: %v", err)
	}
	if err := s.ApplySubscriptionEvent(ctx, subEvent(subID, userID, "active", subBase)); err != nil {
		t.Fatalf("apply older: %v", err)
	}
	if e := entitlement(t, s, userID); e.Premium || *e.Status != "canceled" {
		t.Errorf("after late older event: premium = %v status = %v, want canceled", e.Premium, *e.Status)
	}

	// A newer event still applies, and a replay of the same event is a no-op.
	newer := subEvent(subID, userID, "active", subBase.Add(2*time.Hour))
	for i := 0; i < 2; i++ {
		if err := s.ApplySubscriptionEvent(ctx, newer); err != nil {
			t.Fatalf("apply newest #%d: %v", i+1, err)
		}
	}
	if e := entitlement(t, s, userID); !e.Premium || *e.Status != "active" {
		t.Errorf("after newest event: premium = %v status = %v, want active", e.Premium, *e.Status)
	}
}

// user_id comes from the event that created the row; a later event naming
// another user (tampered custom_data, or a reused id) cannot move it.
func TestIntegration_ApplySubscriptionEvent_UserIsFixedAtCreation(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	owner, other := createSubUser(t, s), createSubUser(t, s)
	subID := "sub_" + uuid.NewString()

	if err := s.ApplySubscriptionEvent(ctx, subEvent(subID, owner, "active", subBase)); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if err := s.ApplySubscriptionEvent(ctx, subEvent(subID, other, "active", subBase.Add(time.Hour))); err != nil {
		t.Fatalf("apply other: %v", err)
	}
	if !entitlement(t, s, owner).Premium {
		t.Error("owner lost premium")
	}
	if entitlement(t, s, other).Premium {
		t.Error("other user gained premium from someone else's subscription")
	}
}

func TestIntegration_ApplySubscriptionEvent_UnknownUser(t *testing.T) {
	s := newTestStore(t)
	err := s.ApplySubscriptionEvent(context.Background(), subEvent("sub_"+uuid.NewString(), uuid.New(), "active", subBase))
	if !errors.Is(err, store.ErrUserNotFound) {
		t.Fatalf("err = %v, want ErrUserNotFound", err)
	}
}

// A user who cancelled one subscription and bought another is premium, and
// the premium subscription is the one reported, even though the cancelled
// one was updated more recently.
func TestIntegration_GetEntitlement_PrefersThePremiumSubscription(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	userID := createSubUser(t, s)
	live := "sub_" + uuid.NewString()

	if err := s.ApplySubscriptionEvent(ctx, subEvent(live, userID, "active", subBase)); err != nil {
		t.Fatalf("apply live: %v", err)
	}
	if err := s.ApplySubscriptionEvent(ctx, subEvent("sub_"+uuid.NewString(), userID, "canceled", subBase)); err != nil {
		t.Fatalf("apply cancelled: %v", err)
	}
	e := entitlement(t, s, userID)
	if !e.Premium || *e.Status != "active" || *e.CustomerID != "ctm_"+live {
		t.Errorf("entitlement = premium %v status %v customer %v, want the active one", e.Premium, *e.Status, *e.CustomerID)
	}
}
