// Package billing talks to Paddle Billing, the merchant of record for the
// premium tier: verifying its webhook signatures and calling the two API
// endpoints the API needs (create a checkout transaction, open the customer
// portal). No Paddle SDK: the surface is small and the repo prefers no new
// dependency.
package billing

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	SandboxBaseURL = "https://sandbox-api.paddle.com"
	LiveBaseURL    = "https://api.paddle.com"
)

// SignatureTolerance bounds how old a webhook's signed timestamp may be.
// Paddle's own default is five seconds. This is wider because the API runs
// on Cloud Run, where a cold start alone can take seconds before the
// handler sees the request, and rejecting a genuine event costs a retry
// cycle. Replays inside the window are harmless: applying an event is
// idempotent (see store.ApplySubscriptionEvent).
const SignatureTolerance = 5 * time.Minute

var ErrBadSignature = errors.New("billing: invalid webhook signature")

// VerifySignature checks a Paddle-Signature header ("ts=<unix>;h1=<hex>")
// against the raw request body. The signed payload is ts + ":" + body,
// HMAC-SHA256 with the notification destination's secret. While a secret
// is being rotated the header carries several h1 values; any match is
// accepted.
func VerifySignature(header string, body []byte, secret string, now time.Time) error {
	if secret == "" {
		return ErrBadSignature
	}
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "ts":
			ts = v
		case "h1":
			sigs = append(sigs, v)
		}
	}
	if ts == "" || len(sigs) == 0 {
		return ErrBadSignature
	}
	unix, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrBadSignature
	}
	age := now.Sub(time.Unix(unix, 0))
	if age > SignatureTolerance || age < -SignatureTolerance {
		return ErrBadSignature
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + ":"))
	mac.Write(body)
	want := mac.Sum(nil)
	for _, s := range sigs {
		got, err := hex.DecodeString(s)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return ErrBadSignature
}

// Client calls the Paddle Billing API.
type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// NewClient returns a client for Paddle's sandbox or live API.
func NewClient(apiKey string, sandbox bool) *Client {
	base := LiveBaseURL
	if sandbox {
		base = SandboxBaseURL
	}
	return &Client{BaseURL: base, APIKey: apiKey, HTTP: &http.Client{Timeout: 8 * time.Second}}
}

// CreateCheckout creates a draft transaction for one unit of priceID and
// returns its id, which Paddle.js opens with Checkout.open({transactionId}).
// userID goes into custom_data; Paddle copies a recurring transaction's
// custom_data onto the subscription it creates, which is how the webhook
// learns whose subscription it is.
func (c *Client) CreateCheckout(ctx context.Context, priceID, userID string) (string, error) {
	body := map[string]any{
		"items":       []map[string]any{{"price_id": priceID, "quantity": 1}},
		"custom_data": map[string]string{"user_id": userID},
	}
	var resp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.post(ctx, "/transactions", body, &resp); err != nil {
		return "", err
	}
	if resp.Data.ID == "" {
		return "", errors.New("billing: create transaction: no id in response")
	}
	return resp.Data.ID, nil
}

// CreatePortalSession returns a one-off customer portal link where the
// customer can cancel, change plan or update their card. Paddle says these
// sessions are temporary and must not be cached.
func (c *Client) CreatePortalSession(ctx context.Context, customerID string) (string, error) {
	var resp struct {
		Data struct {
			URLs struct {
				General struct {
					Overview string `json:"overview"`
				} `json:"general"`
			} `json:"urls"`
		} `json:"data"`
	}
	path := "/customers/" + url.PathEscape(customerID) + "/portal-sessions"
	if err := c.post(ctx, path, map[string]any{}, &resp); err != nil {
		return "", err
	}
	if resp.Data.URLs.General.Overview == "" {
		return "", errors.New("billing: create portal session: no url in response")
	}
	return resp.Data.URLs.General.Overview, nil
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	buf, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	// Pin the API version rather than follow the account default.
	req.Header.Set("Paddle-Version", "1")

	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("billing: POST %s: %w", path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("billing: POST %s: read: %w", path, err)
	}
	if res.StatusCode/100 != 2 {
		// The body is Paddle's error object; it names the failing field but
		// carries no secrets, and it is what makes a misconfigured price id
		// diagnosable from the logs.
		return fmt.Errorf("billing: POST %s: status %d: %s", path, res.StatusCode, bytes.TrimSpace(raw))
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("billing: POST %s: decode: %w", path, err)
	}
	return nil
}
