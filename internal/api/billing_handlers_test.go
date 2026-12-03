package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dleandro/transfer-scout-api/internal/auth"
	"github.com/dleandro/transfer-scout-api/internal/store"
)

const testWebhookSecret = "pdl_ntfset_test"

var webhookNow = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

type fakeBilling struct {
	gotPriceID, gotUserID, gotCustomerID string
	checkoutErr, portalErr               error
}

func (f *fakeBilling) CreateCheckout(_ context.Context, priceID, userID string) (string, error) {
	f.gotPriceID, f.gotUserID = priceID, userID
	return "txn_01", f.checkoutErr
}

func (f *fakeBilling) CreatePortalSession(_ context.Context, customerID string) (string, error) {
	f.gotCustomerID = customerID
	return "https://portal.example/s", f.portalErr
}

func billingServer(fs *fakeStore, fb *fakeBilling) *Server {
	srv := NewServer(fs, "test-secret", nil).WithBilling(BillingConfig{
		Client:        fb,
		WebhookSecret: testWebhookSecret,
		Prices:        map[string]string{"monthly": "pri_m", "yearly": "pri_y"},
	})
	srv.now = func() time.Time { return webhookNow }
	return srv
}

func signedWebhook(body string) *http.Request {
	ts := strconv.FormatInt(webhookNow.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(testWebhookSecret))
	mac.Write([]byte(ts + ":" + body))
	req := httptest.NewRequest(http.MethodPost, "/webhooks/paddle", strings.NewReader(body))
	req.Header.Set("Paddle-Signature", "ts="+ts+";h1="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func subscriptionEvent(eventType, userID string) string {
	return `{"event_id":"evt_1","event_type":"` + eventType + `","occurred_at":"2020-01-01T00:00:00.5Z",
	"data":{"id":"sub_1","status":"active","customer_id":"ctm_1","custom_data":{"user_id":"` + userID + `"},
	"items":[{"price":{"id":"pri_m"}}],
	"current_billing_period":{"starts_at":"2020-01-01T00:00:00Z","ends_at":"2020-02-01T00:00:00Z"},
	"scheduled_change":{"action":"cancel","effective_at":"2020-02-01T00:00:00Z","resume_at":null}}}`
}

// The webhook goes through Router(): it must be reachable without a bearer
// token, since Paddle's servers are the caller.
func TestPaddleWebhook_AppliesSubscriptionEvent(t *testing.T) {
	userID := uuid.New()
	fs := &fakeStore{}
	srv := billingServer(fs, &fakeBilling{})

	w := httptest.NewRecorder()
	srv.Router().ServeHTTP(w, signedWebhook(subscriptionEvent("subscription.created", userID.String())))

	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204, body=%s", w.Code, w.Body.String())
	}
	if len(fs.appliedEvents) != 1 {
		t.Fatalf("applied %d events, want 1", len(fs.appliedEvents))
	}
	e := fs.appliedEvents[0]
	periodEnd := time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC)
	if e.SubscriptionID != "sub_1" || e.UserID != userID || e.CustomerID != "ctm_1" || e.Status != "active" {
		t.Errorf("event = %+v", e)
	}
	if e.PriceID == nil || *e.PriceID != "pri_m" {
		t.Errorf("PriceID = %v, want pri_m", e.PriceID)
	}
	if e.CurrentPeriodEnd == nil || !e.CurrentPeriodEnd.Equal(periodEnd) {
		t.Errorf("CurrentPeriodEnd = %v, want %v", e.CurrentPeriodEnd, periodEnd)
	}
	if e.ScheduledCancelAt == nil || !e.ScheduledCancelAt.Equal(periodEnd) {
		t.Errorf("ScheduledCancelAt = %v, want %v", e.ScheduledCancelAt, periodEnd)
	}
	if want := time.Date(2020, 1, 1, 0, 0, 0, 500_000_000, time.UTC); !e.OccurredAt.Equal(want) {
		t.Errorf("OccurredAt = %v, want %v", e.OccurredAt, want)
	}
}

func TestPaddleWebhook_ScheduledPauseIsNotACancel(t *testing.T) {
	fs := &fakeStore{}
	srv := billingServer(fs, &fakeBilling{})
	body := strings.Replace(subscriptionEvent("subscription.updated", uuid.NewString()), `"action":"cancel"`, `"action":"pause"`, 1)

	w := httptest.NewRecorder()
	srv.Router().ServeHTTP(w, signedWebhook(body))

	if w.Code != http.StatusNoContent || len(fs.appliedEvents) != 1 {
		t.Fatalf("status = %d, applied = %d", w.Code, len(fs.appliedEvents))
	}
	if fs.appliedEvents[0].ScheduledCancelAt != nil {
		t.Errorf("ScheduledCancelAt = %v, want nil for a scheduled pause", fs.appliedEvents[0].ScheduledCancelAt)
	}
}

func TestPaddleWebhook_Rejections(t *testing.T) {
	valid := subscriptionEvent("subscription.created", uuid.NewString())
	tests := []struct {
		name string
		req  func() *http.Request
		want int
	}{
		{"unsigned", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "/webhooks/paddle", strings.NewReader(valid))
		}, http.StatusUnauthorized},
		{"signed body then tampered", func() *http.Request {
			r := signedWebhook(valid)
			sig := r.Header.Get("Paddle-Signature")
			r = httptest.NewRequest(http.MethodPost, "/webhooks/paddle", strings.NewReader(strings.Replace(valid, "active", "trialing", 1)))
			r.Header.Set("Paddle-Signature", sig)
			return r
		}, http.StatusUnauthorized},
		{"not json", func() *http.Request { return signedWebhook("not json") }, http.StatusBadRequest},
		{"subscription without id", func() *http.Request {
			return signedWebhook(strings.Replace(valid, `"id":"sub_1"`, `"id":""`, 1))
		}, http.StatusBadRequest},
		{"subscription without occurred_at", func() *http.Request {
			return signedWebhook(strings.Replace(valid, `"occurred_at":"2020-01-01T00:00:00.5Z",`, ``, 1))
		}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := &fakeStore{}
			w := httptest.NewRecorder()
			billingServer(fs, &fakeBilling{}).Router().ServeHTTP(w, tt.req())
			if w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
			if len(fs.appliedEvents) != 0 {
				t.Errorf("applied %d events, want 0", len(fs.appliedEvents))
			}
		})
	}
}

// Events that can never apply are acknowledged (2xx) so Paddle stops
// resending them, and nothing is written.
func TestPaddleWebhook_AcknowledgesWithoutApplying(t *testing.T) {
	tests := []struct {
		name string
		body string
		err  error
	}{
		{"non-subscription event", strings.Replace(subscriptionEvent("x", uuid.NewString()), `"event_type":"x"`, `"event_type":"transaction.completed"`, 1), nil},
		{"no user id", subscriptionEvent("subscription.created", ""), nil},
		{"user id not a uuid", subscriptionEvent("subscription.created", "abc"), nil},
		{"unknown user", subscriptionEvent("subscription.created", uuid.NewString()), store.ErrUserNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := &fakeStore{applyEventErr: tt.err}
			w := httptest.NewRecorder()
			billingServer(fs, &fakeBilling{}).Router().ServeHTTP(w, signedWebhook(tt.body))
			if w.Code != http.StatusNoContent {
				t.Errorf("status = %d, want 204", w.Code)
			}
			if len(fs.appliedEvents) != 0 {
				t.Errorf("applied %d events, want 0", len(fs.appliedEvents))
			}
		})
	}
}

// A database error is a 5xx so Paddle retries the event.
func TestPaddleWebhook_StoreErrorIsRetryable(t *testing.T) {
	fs := &fakeStore{applyEventErr: errors.New("db down")}
	w := httptest.NewRecorder()
	billingServer(fs, &fakeBilling{}).Router().ServeHTTP(w, signedWebhook(subscriptionEvent("subscription.updated", uuid.NewString())))
	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", w.Code)
	}
}

func TestBilling_UnconfiguredIs503(t *testing.T) {
	srv := NewServer(&fakeStore{}, "test-secret", nil)
	token, _ := auth.IssueToken(uuid.New(), "test-secret", time.Hour)

	for _, path := range []string{"/webhooks/paddle", "/api/v1/me/billing/checkout", "/api/v1/me/billing/portal"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"plan":"monthly"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		srv.Router().ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d, want 503", path, w.Code)
		}
	}
}

func TestBilling_RoutesRequireAuth(t *testing.T) {
	srv := billingServer(&fakeStore{}, &fakeBilling{})
	for _, rt := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/me/premium"},
		{http.MethodPost, "/api/v1/me/billing/checkout"},
		{http.MethodPost, "/api/v1/me/billing/portal"},
	} {
		w := httptest.NewRecorder()
		srv.Router().ServeHTTP(w, httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{"plan":"monthly"}`)))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: status = %d, want 401", rt.method, rt.path, w.Code)
		}
	}
}

func authed(method, path, body string, userID uuid.UUID) *http.Request {
	token, _ := auth.IssueToken(userID, "test-secret", time.Hour)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func TestGetPremium(t *testing.T) {
	userID := uuid.New()
	status, cust := "active", "ctm_1"
	end := time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC)
	fs := &fakeStore{entitlement: store.Entitlement{Premium: true, Status: &status, CustomerID: &cust, CurrentPeriodEnd: &end}}

	w := httptest.NewRecorder()
	billingServer(fs, &fakeBilling{}).Router().ServeHTTP(w, authed(http.MethodGet, "/api/v1/me/premium", "", userID))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	if fs.gotID != userID {
		t.Errorf("entitlement looked up for %v, want caller %v", fs.gotID, userID)
	}
	want := `{"premium":true,"status":"active","renews_at":"2020-02-01T00:00:00Z","cancels_at":null,"can_manage":true}`
	if got := strings.TrimSpace(w.Body.String()); got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
	if strings.Contains(w.Body.String(), "ctm_1") {
		t.Error("response leaks the Paddle customer id")
	}
}

func TestGetPremium_NeverSubscribed(t *testing.T) {
	w := httptest.NewRecorder()
	billingServer(&fakeStore{}, &fakeBilling{}).Router().ServeHTTP(w, authed(http.MethodGet, "/api/v1/me/premium", "", uuid.New()))
	want := `{"premium":false,"status":null,"renews_at":null,"cancels_at":null,"can_manage":false}`
	if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusOK || got != want {
		t.Errorf("status = %d body = %s, want 200 %s", w.Code, got, want)
	}
}

func TestCreateCheckout(t *testing.T) {
	userID := uuid.New()
	for _, tt := range []struct {
		plan, wantPrice string
	}{{"monthly", "pri_m"}, {"yearly", "pri_y"}} {
		fb := &fakeBilling{}
		w := httptest.NewRecorder()
		billingServer(&fakeStore{}, fb).Router().ServeHTTP(w, authed(http.MethodPost, "/api/v1/me/billing/checkout", `{"plan":"`+tt.plan+`"}`, userID))

		if w.Code != http.StatusCreated {
			t.Fatalf("%s: status = %d, body=%s", tt.plan, w.Code, w.Body.String())
		}
		var resp map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		if resp["transaction_id"] != "txn_01" {
			t.Errorf("%s: body = %s", tt.plan, w.Body.String())
		}
		if fb.gotPriceID != tt.wantPrice || fb.gotUserID != userID.String() {
			t.Errorf("%s: checkout for price=%q user=%q, want %q %q", tt.plan, fb.gotPriceID, fb.gotUserID, tt.wantPrice, userID)
		}
	}
}

func TestCreateCheckout_Refusals(t *testing.T) {
	status := "active"
	tests := []struct {
		name string
		body string
		fs   *fakeStore
		fb   *fakeBilling
		want int
	}{
		{"unknown plan", `{"plan":"lifetime"}`, &fakeStore{}, &fakeBilling{}, http.StatusBadRequest},
		{"raw price id", `{"plan":"pri_m"}`, &fakeStore{}, &fakeBilling{}, http.StatusBadRequest},
		{"bad json", `{`, &fakeStore{}, &fakeBilling{}, http.StatusBadRequest},
		{"already premium", `{"plan":"monthly"}`, &fakeStore{entitlement: store.Entitlement{Premium: true, Status: &status}}, &fakeBilling{}, http.StatusConflict},
		{"paddle error", `{"plan":"monthly"}`, &fakeStore{}, &fakeBilling{checkoutErr: errors.New("boom")}, http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			billingServer(tt.fs, tt.fb).Router().ServeHTTP(w, authed(http.MethodPost, "/api/v1/me/billing/checkout", tt.body, uuid.New()))
			if w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
			if tt.want != http.StatusBadGateway && tt.fb.gotPriceID != "" {
				t.Errorf("Paddle was called (price %q), want no call", tt.fb.gotPriceID)
			}
		})
	}
}

func TestCreatePortalSession(t *testing.T) {
	cust := "ctm_1"
	fb := &fakeBilling{}
	w := httptest.NewRecorder()
	billingServer(&fakeStore{entitlement: store.Entitlement{CustomerID: &cust}}, fb).Router().
		ServeHTTP(w, authed(http.MethodPost, "/api/v1/me/billing/portal", "", uuid.New()))

	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"url":"https://portal.example/s"`) {
		t.Fatalf("status = %d body = %s", w.Code, w.Body.String())
	}
	if fb.gotCustomerID != "ctm_1" {
		t.Errorf("portal for %q, want ctm_1", fb.gotCustomerID)
	}
}

func TestCreatePortalSession_NoSubscriptionIs404(t *testing.T) {
	fb := &fakeBilling{}
	w := httptest.NewRecorder()
	billingServer(&fakeStore{}, fb).Router().ServeHTTP(w, authed(http.MethodPost, "/api/v1/me/billing/portal", "", uuid.New()))
	if w.Code != http.StatusNotFound || fb.gotCustomerID != "" {
		t.Errorf("status = %d, portal called for %q; want 404 and no call", w.Code, fb.gotCustomerID)
	}
}
