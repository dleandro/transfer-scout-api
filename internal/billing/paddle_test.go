package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

var fixedNow = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

func sign(secret string, ts int64, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10) + ":" + body))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignature(t *testing.T) {
	const secret = "pdl_ntfset_test"
	const body = `{"event_type":"subscription.created"}`
	ts := fixedNow.Unix()
	good := sign(secret, ts, body)
	header := func(ts int64, h1 ...string) string {
		h := "ts=" + strconv.FormatInt(ts, 10)
		for _, s := range h1 {
			h += ";h1=" + s
		}
		return h
	}

	tests := []struct {
		name   string
		header string
		body   string
		secret string
		ok     bool
	}{
		{"valid", header(ts, good), body, secret, true},
		{"valid at the edge of the tolerance", header(ts-int64(SignatureTolerance/time.Second), sign(secret, ts-int64(SignatureTolerance/time.Second), body)), body, secret, true},
		{"rotation: second h1 matches", header(ts, strings.Repeat("ab", 32), good), body, secret, true},
		{"wrong secret", header(ts, sign("other", ts, body)), body, secret, false},
		{"body tampered", header(ts, good), body + " ", secret, false},
		{"signature over a different timestamp", header(ts+1, good), body, secret, false},
		{"too old", header(ts-int64(SignatureTolerance/time.Second)-1, sign(secret, ts-int64(SignatureTolerance/time.Second)-1, body)), body, secret, false},
		{"too far in the future", header(ts+int64(SignatureTolerance/time.Second)+1, sign(secret, ts+int64(SignatureTolerance/time.Second)+1, body)), body, secret, false},
		{"no h1", header(ts), body, secret, false},
		{"no ts", "h1=" + good, body, secret, false},
		{"non-numeric ts", "ts=abc;h1=" + good, body, secret, false},
		{"not hex", header(ts, "zz"), body, secret, false},
		{"empty header", "", body, secret, false},
		{"empty secret", header(ts, sign("", ts, body)), body, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := VerifySignature(tt.header, []byte(tt.body), tt.secret, fixedNow)
			if (err == nil) != tt.ok {
				t.Fatalf("VerifySignature() err = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestClient_CreateCheckout(t *testing.T) {
	var gotPath, gotAuth, gotVersion string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotVersion = r.Method+" "+r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Paddle-Version")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"id":"txn_01"}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "key_1", HTTP: srv.Client()}
	id, err := c.CreateCheckout(context.Background(), "pri_m", "user-1")
	if err != nil {
		t.Fatalf("CreateCheckout: %v", err)
	}
	if id != "txn_01" {
		t.Errorf("id = %q, want txn_01", id)
	}
	if gotPath != "POST /transactions" || gotAuth != "Bearer key_1" || gotVersion != "1" {
		t.Errorf("request = %q auth=%q version=%q", gotPath, gotAuth, gotVersion)
	}
	b, _ := json.Marshal(gotBody)
	if want := `{"custom_data":{"user_id":"user-1"},"items":[{"price_id":"pri_m","quantity":1}]}`; string(b) != want {
		t.Errorf("body = %s, want %s", b, want)
	}
}

func TestClient_ErrorStatusIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"bad_request","detail":"price not found"}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()}
	_, err := c.CreateCheckout(context.Background(), "pri_missing", "u")
	if err == nil || !strings.Contains(err.Error(), "status 400") || !strings.Contains(err.Error(), "price not found") {
		t.Fatalf("err = %v, want status 400 with Paddle's detail", err)
	}
	if _, err := c.CreatePortalSession(context.Background(), "ctm_1"); err == nil {
		t.Fatal("CreatePortalSession: want error on 400")
	}
}

func TestClient_CreatePortalSession(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.Method + " " + r.URL.EscapedPath()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"urls":{"general":{"overview":"https://portal.example/x"}}}}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()}
	link, err := c.CreatePortalSession(context.Background(), "ctm_1/../x")
	if err != nil {
		t.Fatalf("CreatePortalSession: %v", err)
	}
	if link != "https://portal.example/x" {
		t.Errorf("url = %q", link)
	}
	if gotPath != "POST /customers/ctm_1%2F..%2Fx/portal-sessions" {
		t.Errorf("path = %q, want the customer id escaped into one segment", gotPath)
	}
}

func TestNewClient_SandboxUnlessLive(t *testing.T) {
	if got := NewClient("k", true).BaseURL; got != SandboxBaseURL {
		t.Errorf("sandbox base = %q", got)
	}
	if got := NewClient("k", false).BaseURL; got != LiveBaseURL {
		t.Errorf("live base = %q", got)
	}
}
