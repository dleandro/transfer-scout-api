package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/auth"
	"github.com/dleandro/transfer-scout-api/internal/billing"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

// maxWebhookBodyBytes is larger than maxRequestBodyBytes: a Paddle event
// carries the whole entity (items, prices, products), and rejecting a
// genuine one only buys a retry loop.
const maxWebhookBodyBytes = 1 << 20

// Billing is the subset of *billing.Client the API needs; an interface so
// handlers can be tested without calling Paddle.
type Billing interface {
	CreateCheckout(ctx context.Context, priceID, userID string) (string, error)
	CreatePortalSession(ctx context.Context, customerID string) (string, error)
}

// BillingConfig wires the premium tier into a Server. A zero value leaves
// billing off: the checkout and portal endpoints answer 503, and so does
// the webhook, so Paddle keeps retrying until it is configured.
type BillingConfig struct {
	Client        Billing
	WebhookSecret string
	// Prices maps a plan name the web sends ("monthly", "yearly") to a
	// Paddle price id (pri_...). The client never sends a price id itself.
	Prices map[string]string
}

// WithBilling enables the premium tier endpoints.
func (s *Server) WithBilling(cfg BillingConfig) *Server {
	s.billing = cfg
	return s
}

// handlePaddleWebhook applies Paddle subscription.* events to the
// subscriptions table. It is the only writer of premium state.
//
// Status codes follow what Paddle should do next: 2xx for anything it
// should not resend (applied, ignored event type, or an event that can
// never apply such as an unknown user), 401 for a bad signature, 5xx when
// a retry could succeed (not configured yet, database error).
func (s *Server) handlePaddleWebhook(w http.ResponseWriter, r *http.Request) {
	if s.billing.WebhookSecret == "" {
		http.Error(w, "billing not configured", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes))
	if err != nil {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err := billing.VerifySignature(r.Header.Get("Paddle-Signature"), body, s.billing.WebhookSecret, s.now()); err != nil {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	var env struct {
		EventID    string          `json:"event_id"`
		EventType  string          `json:"event_type"`
		OccurredAt time.Time       `json:"occurred_at"`
		Data       json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(env.EventType, "subscription.") {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	var sub struct {
		ID         string `json:"id"`
		Status     string `json:"status"`
		CustomerID string `json:"customer_id"`
		CustomData struct {
			UserID string `json:"user_id"`
		} `json:"custom_data"`
		Items []struct {
			Price struct {
				ID string `json:"id"`
			} `json:"price"`
		} `json:"items"`
		CurrentBillingPeriod *struct {
			EndsAt time.Time `json:"ends_at"`
		} `json:"current_billing_period"`
		ScheduledChange *struct {
			Action      string    `json:"action"`
			EffectiveAt time.Time `json:"effective_at"`
		} `json:"scheduled_change"`
	}
	if err := json.Unmarshal(env.Data, &sub); err != nil || sub.ID == "" || sub.Status == "" || env.OccurredAt.IsZero() {
		http.Error(w, "invalid subscription payload", http.StatusBadRequest)
		return
	}

	userID, err := uuid.Parse(sub.CustomData.UserID)
	if err != nil {
		// Not created through our checkout (e.g. made by hand in the Paddle
		// dashboard). Nothing to attach it to; resending will not change that.
		slog.Warn("paddle webhook: subscription without a user id", "event_id", env.EventID, "subscription", sub.ID)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	ev := store.SubscriptionEvent{
		SubscriptionID: sub.ID,
		UserID:         userID,
		CustomerID:     sub.CustomerID,
		Status:         sub.Status,
		OccurredAt:     env.OccurredAt,
	}
	if len(sub.Items) > 0 && sub.Items[0].Price.ID != "" {
		ev.PriceID = &sub.Items[0].Price.ID
	}
	if p := sub.CurrentBillingPeriod; p != nil && !p.EndsAt.IsZero() {
		ev.CurrentPeriodEnd = &p.EndsAt
	}
	if c := sub.ScheduledChange; c != nil && c.Action == "cancel" && !c.EffectiveAt.IsZero() {
		ev.ScheduledCancelAt = &c.EffectiveAt
	}

	if err := s.store.ApplySubscriptionEvent(r.Context(), ev); err != nil {
		if errors.Is(err, store.ErrUserNotFound) {
			slog.Warn("paddle webhook: unknown user", "event_id", env.EventID, "subscription", sub.ID)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		slog.Error("paddle webhook: apply", "event_id", env.EventID, "error", err)
		http.Error(w, "failed to apply event", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type premiumResponse struct {
	Premium bool    `json:"premium"`
	Status  *string `json:"status"`
	// RenewsAt is the end of the paid period; CancelsAt is set when the
	// user has cancelled and premium ends then instead of renewing.
	RenewsAt  *time.Time `json:"renews_at"`
	CancelsAt *time.Time `json:"cancels_at"`
	// CanManage says the portal endpoint will work (a Paddle customer
	// exists). The customer id itself stays server-side.
	CanManage bool `json:"can_manage"`
}

func (s *Server) handleGetPremium(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	e, err := s.store.GetEntitlement(r.Context(), userID)
	if err != nil {
		http.Error(w, "failed to load premium status", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, premiumResponse{
		Premium:   e.Premium,
		Status:    e.Status,
		RenewsAt:  e.CurrentPeriodEnd,
		CancelsAt: e.ScheduledCancelAt,
		CanManage: e.CustomerID != nil,
	})
}

// handleCreateCheckout creates a Paddle transaction for the caller and
// returns its id for Paddle.js to open. The plan name is mapped to a price
// id here so a client cannot pick an arbitrary Paddle price.
func (s *Server) handleCreateCheckout(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if s.billing.Client == nil {
		http.Error(w, "billing not configured", http.StatusServiceUnavailable)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	var body struct {
		Plan string `json:"plan"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	priceID, ok := s.billing.Prices[body.Plan]
	if !ok || priceID == "" {
		http.Error(w, "unknown plan", http.StatusBadRequest)
		return
	}

	e, err := s.store.GetEntitlement(r.Context(), userID)
	if err != nil {
		http.Error(w, "failed to load premium status", http.StatusInternalServerError)
		return
	}
	if e.Premium {
		// A second subscription would bill twice; plan changes go through
		// the customer portal.
		http.Error(w, "already premium", http.StatusConflict)
		return
	}

	txnID, err := s.billing.Client.CreateCheckout(r.Context(), priceID, userID.String())
	if err != nil {
		slog.Error("billing: create checkout", "error", err)
		http.Error(w, "payment provider error", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"transaction_id": txnID})
}

// handleCreatePortalSession returns a fresh Paddle customer portal link.
func (s *Server) handleCreatePortalSession(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if s.billing.Client == nil {
		http.Error(w, "billing not configured", http.StatusServiceUnavailable)
		return
	}
	e, err := s.store.GetEntitlement(r.Context(), userID)
	if err != nil {
		http.Error(w, "failed to load premium status", http.StatusInternalServerError)
		return
	}
	if e.CustomerID == nil {
		http.Error(w, "no subscription", http.StatusNotFound)
		return
	}
	link, err := s.billing.Client.CreatePortalSession(r.Context(), *e.CustomerID)
	if err != nil {
		slog.Error("billing: create portal session", "error", err)
		http.Error(w, "payment provider error", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"url": link})
}
