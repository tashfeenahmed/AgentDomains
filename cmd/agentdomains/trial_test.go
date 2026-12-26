package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestTrialLine pins the trial line `whoami` prints for a free account.
func TestTrialLine(t *testing.T) {
	tests := []struct {
		name     string
		endsAt   any
		daysLeft any
		want     []string
	}{
		{"pro or trial off: silent", nil, nil, nil},
		{"days left", "2027-01-07T12:00:00Z", float64(30), []string{"30 days left", "7 January 2027", "stop working"}},
		{"one day", "2027-01-07T12:00:00Z", float64(1), []string{"1 day left", "7 January 2027"}},
		{"ended", "2027-01-07T12:00:00Z", float64(0), []string{"ended on 7 January 2027", "agentdomains upgrade", "$1/month or $10/year"}},
		{"no day count", "2027-01-07T12:00:00Z", nil, []string{"ends 7 January 2027"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := trialLine(tt.endsAt, tt.daysLeft)
			if tt.want == nil {
				if got != "" {
					t.Fatalf("trialLine = %q, want empty", got)
				}
				return
			}
			for _, s := range tt.want {
				if !strings.Contains(got, s) {
					t.Errorf("trialLine = %q, want it to contain %q", got, s)
				}
			}
			if strings.Contains(got, "—") {
				t.Errorf("trialLine has an em dash: %q", got)
			}
		})
	}
}

func TestProPriceIsCurrent(t *testing.T) {
	if proPrice != "$1/month or $10/year" {
		t.Fatalf("proPrice = %q", proPrice)
	}
}

func TestVisitsPath(t *testing.T) {
	if got := visitsPath("shop", &globals{}, 0); got != "/v1/subdomains/shop/visits" {
		t.Errorf("no flags: %q", got)
	}
	if got := visitsPath("shop", &globals{domain: "makes.fyi"}, 7); got != "/v1/subdomains/shop/visits?domain=makes.fyi&days=7" {
		t.Errorf("domain+days: %q", got)
	}
	if got := visitsPath("shop", &globals{}, 7); got != "/v1/subdomains/shop/visits?days=7" {
		t.Errorf("days: %q", got)
	}
}

func TestPrintVisits(t *testing.T) {
	var b bytes.Buffer
	printVisits(&b, map[string]any{
		"fqdn": "shop.makes.fyi", "days": float64(30),
		"total":         map[string]any{"requests": float64(120), "page_views": float64(80)},
		"daily":         []any{map[string]any{"day": "2026-12-07", "requests": float64(12), "page_views": float64(8)}},
		"top_countries": []any{map[string]any{"country": "IE", "requests": float64(50)}},
	})
	got := b.String()
	for _, s := range []string{"shop.makes.fyi, last 30 days", "120 requests, 80 page views", "2026-12-07  12 requests", "IE  50 requests"} {
		if !strings.Contains(got, s) {
			t.Errorf("printVisits output missing %q:\n%s", s, got)
		}
	}
}
