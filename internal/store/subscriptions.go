package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrUserNotFound is returned when a subscription event names a user id
// that has no row in users (deleted, or custom_data from another app).
var ErrUserNotFound = errors.New("store: user not found")

// premiumStatuses are the Paddle subscription statuses that grant premium.
// past_due is included on purpose: Paddle is still retrying the payment,
// and cutting a paying user off on the first failed card attempt is worse
// than a few days' grace. Paddle moves the subscription to canceled (or
// paused) when its retries give up, and that event revokes it.
var premiumStatuses = []string{"active", "trialing", "past_due"}

// SubscriptionEvent is one Paddle subscription.* webhook, reduced to what
// the subscriptions table stores.
type SubscriptionEvent struct {
	SubscriptionID    string
	UserID            uuid.UUID
	CustomerID        string
	Status            string
	PriceID           *string
	CurrentPeriodEnd  *time.Time
	ScheduledCancelAt *time.Time
	OccurredAt        time.Time
}

// ApplySubscriptionEvent records the state a subscription event reports.
// It is idempotent and order-safe: the row is only updated when the event
// is at least as new as the last one applied, so a replayed or late,
// out-of-order event is a no-op rather than a rollback (Paddle does not
// guarantee delivery order). user_id is set when the row is created and
// never changed by a later event.
func (s *Store) ApplySubscriptionEvent(ctx context.Context, e SubscriptionEvent) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO subscriptions (paddle_subscription_id, user_id, paddle_customer_id,
			status, price_id, current_period_end, scheduled_cancel_at, last_event_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (paddle_subscription_id) DO UPDATE SET
			paddle_customer_id  = EXCLUDED.paddle_customer_id,
			status              = EXCLUDED.status,
			price_id            = EXCLUDED.price_id,
			current_period_end  = EXCLUDED.current_period_end,
			scheduled_cancel_at = EXCLUDED.scheduled_cancel_at,
			last_event_at       = EXCLUDED.last_event_at,
			updated_at          = now()
		WHERE subscriptions.last_event_at <= EXCLUDED.last_event_at`,
		e.SubscriptionID, e.UserID, e.CustomerID, e.Status, e.PriceID,
		e.CurrentPeriodEnd, e.ScheduledCancelAt, e.OccurredAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgForeignKeyViolation {
			return ErrUserNotFound
		}
		return fmt.Errorf("store: apply subscription event: %w", err)
	}
	return nil
}

// Entitlement is a user's premium state, for GET /me/premium.
type Entitlement struct {
	Premium bool
	// Status, CustomerID, CurrentPeriodEnd and ScheduledCancelAt describe
	// the user's most relevant subscription: a premium one if any, else the
	// most recently updated. All are nil for a user who never subscribed.
	Status            *string
	CustomerID        *string
	CurrentPeriodEnd  *time.Time
	ScheduledCancelAt *time.Time
}

// GetEntitlement reports whether userID currently has premium.
func (s *Store) GetEntitlement(ctx context.Context, userID uuid.UUID) (Entitlement, error) {
	var (
		e      Entitlement
		status string
		cust   string
	)
	err := s.Pool.QueryRow(ctx, `
		SELECT status = ANY($2::text[]), status, paddle_customer_id,
			current_period_end, scheduled_cancel_at
		FROM subscriptions
		WHERE user_id = $1
		ORDER BY status = ANY($2::text[]) DESC, updated_at DESC
		LIMIT 1`, userID, premiumStatuses).
		Scan(&e.Premium, &status, &cust, &e.CurrentPeriodEnd, &e.ScheduledCancelAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entitlement{}, nil
	}
	if err != nil {
		return Entitlement{}, fmt.Errorf("store: get entitlement: %w", err)
	}
	e.Status, e.CustomerID = &status, &cust
	return e, nil
}
