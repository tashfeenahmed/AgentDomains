package main

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tashfeenahmed/AgentDomains/internal/client"
	"github.com/tashfeenahmed/AgentDomains/internal/config"
)

func TestR3GuardExistingSignupProtectsConfiguredKey(t *testing.T) {
	if err := guardExistingSignup(config.Config{}); err != nil {
		t.Fatalf("empty config refused: %v", err)
	}
	err := guardExistingSignup(config.Config{APIKey: "adom_existing"})
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("existing key error = %v, want refusal mentioning --force", err)
	}
}

func TestR3CheckRetryAfterHandlesHeaderAndHugeOverflow(t *testing.T) {
	// Huge retry_after must NOT overflow int64 into a negative duration and bypass maxCheckRetryWait.
	hugeErr := &client.APIError{Status: 429, Body: map[string]any{"retry_after": 1e20}}
	if wait, ok := checkRetryAfter(hugeErr); ok {
		t.Fatalf("huge retry_after returned ok=true wait=%v, want false", wait)
	}

	// NaN retry_after falls back to HTTP Retry-After header when present.
	hdrErr := &client.APIError{Status: 429, Body: map[string]any{"retry_after": math.NaN()}, RetryAfter: 5}
	wait, ok := checkRetryAfter(hdrErr)
	if !ok || wait != 5*time.Second {
		t.Fatalf("Retry-After header fallback = (%v, %v), want (5s, true)", wait, ok)
	}

	// HTTP Retry-After exceeding maxCheckRetryWait must refuse retrying.
	longHdrErr := &client.APIError{Status: 429, Body: map[string]any{}, RetryAfter: 120}
	if wait, ok := checkRetryAfter(longHdrErr); ok {
		t.Fatalf("long Retry-After header returned ok=true wait=%v, want false", wait)
	}

	// apiHint falls back to RetryAfter header when body omits retry_after.
	hint := apiHint(&client.APIError{Status: 429, Body: map[string]any{}, RetryAfter: 45}, "")
	if !strings.Contains(hint, "45 second(s)") {
		t.Fatalf("apiHint = %q, want mention of 45 second(s)", hint)
	}
}

func TestR3ClientCapturesRetryAfterHeaderAndOmitsContentTypeOnNilBody(t *testing.T) {
	var seenCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCT = r.Header.Get("Content-Type")
		w.Header().Set("Retry-After", "17")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("slow down"))
	}))
	defer srv.Close()

	c := client.New(srv.URL, "", "test")
	err := c.Do("GET", "/v1/available?label=foo", nil, nil)
	if seenCT != "" {
		t.Fatalf("GET with nil body sent Content-Type %q, want empty", seenCT)
	}
	apiErr, ok := err.(*client.APIError)
	if !ok || apiErr.Status != 429 || apiErr.RetryAfter != 17 {
		t.Fatalf("err = %#v, want *APIError status=429 RetryAfter=17", err)
	}
}

func TestR3ExpiryLineIgnoresInvalidTimestamps(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	for _, bad := range []any{0.0, -10.0, math.NaN(), math.Inf(1)} {
		if got := expiryLine(now, bad, nil); got != "" {
			t.Fatalf("expiryLine(%v) = %q, want empty", bad, got)
		}
	}
}
