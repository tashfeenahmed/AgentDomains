package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tashfeenahmed/AgentDomains/internal/config"
)

// upgrade asks for a checkout with the account's key and the chosen interval;
// billing asks for the portal. Under `go test` stdout is not a terminal, so
// neither tries to open a browser.
func TestUpgradeAndBillingHitTheBillingEndpoints(t *testing.T) {
	type call struct {
		method, path, auth, interval string
	}
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		iv, _ := body["interval"].(string)
		calls = append(calls, call{r.Method, r.URL.Path, r.Header.Get("Authorization"), iv})
		w.Write([]byte(`{"kind":"checkout","url":"https://checkout.stripe.test/x"}`))
	}))
	defer srv.Close()

	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENTDOMAINS_API_KEY", "adom_key")
	cmdUpgrade([]string{"--api-url", srv.URL, "--json"})
	cmdUpgrade([]string{"--yearly", "--api-url", srv.URL, "--json"})
	cmdBilling([]string{"--api-url", srv.URL, "--json"})

	want := []call{
		{"POST", "/v1/billing/checkout", "Bearer adom_key", "month"},
		{"POST", "/v1/billing/checkout", "Bearer adom_key", "year"},
		{"POST", "/v1/billing/portal", "Bearer adom_key", ""},
	}
	if len(calls) != len(want) {
		t.Fatalf("made %d calls, want %d: %+v", len(calls), len(want), calls)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Errorf("call %d = %+v, want %+v", i, calls[i], want[i])
		}
	}
	if isTerminal() {
		t.Log("stdout is a terminal in this run; browser opening was not exercised")
	}
}

func TestValidateBrowserURL(t *testing.T) {
	for _, good := range []string{
		"https://checkout.stripe.com/c/pay/cs_test_123",
		"http://localhost:8080/portal",
	} {
		if _, err := validateBrowserURL(good); err != nil {
			t.Errorf("validateBrowserURL(%q) errored: %v", good, err)
		}
	}
	for _, bad := range []string{
		"",
		"file:///System/Applications/Calculator.app",
		"javascript:alert(1)",
		"-a Calculator",
		"https://:443/nohost",
		"ssh://evil.example/foo",
	} {
		if got, err := validateBrowserURL(bad); err == nil {
			t.Errorf("validateBrowserURL(%q) = %q, want error", bad, got)
		}
	}
}

func TestClearDeletedConfigOnlyClearsMatchingDiskKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	saved := config.Config{APIURL: "https://api.agentdomains.co", APIKey: "adom_saved", AccountID: "acc_1"}
	if err := config.Save(saved); err != nil {
		t.Fatalf("save: %v", err)
	}
	// Deleting a different account (via env var) must leave disk config intact.
	if clearDeletedConfig("adom_other") {
		t.Fatal("clearDeletedConfig cleared unrelated disk key")
	}
	got, ok := config.LoadDisk()
	if !ok || got.APIKey != "adom_saved" || got.AccountID != "acc_1" {
		t.Fatalf("disk config altered: %+v (ok=%v)", got, ok)
	}
	// Deleting the saved account clears APIKey/AccountID while keeping APIURL.
	if !clearDeletedConfig("adom_saved") {
		t.Fatal("clearDeletedConfig did not clear matching disk key")
	}
	got, ok = config.LoadDisk()
	if !ok || got.APIKey != "" || got.AccountID != "" || got.APIURL != "https://api.agentdomains.co" {
		t.Fatalf("unexpected disk config after clear: %+v (ok=%v)", got, ok)
	}
}
