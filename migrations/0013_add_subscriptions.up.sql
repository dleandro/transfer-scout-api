-- Premium subscriptions, as reported by Paddle (the merchant of record).
-- One row per Paddle subscription, keyed on Paddle's own id so a webhook
-- replay or a retry upserts the same row. Rows are only ever written from
-- signature-verified webhooks; the client never asserts its own status.
--
-- last_event_at is the occurred_at of the newest event applied. Paddle does
-- not guarantee delivery order, so an older event arriving late must not
-- overwrite a newer one (see store.ApplySubscriptionEvent).
CREATE TABLE subscriptions (
    paddle_subscription_id  TEXT PRIMARY KEY,
    user_id                 UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    paddle_customer_id      TEXT NOT NULL,
    status                  TEXT NOT NULL,
    price_id                TEXT,
    current_period_end      TIMESTAMPTZ,
    scheduled_cancel_at     TIMESTAMPTZ,
    last_event_at           TIMESTAMPTZ NOT NULL,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_subscriptions_user_id ON subscriptions (user_id);
