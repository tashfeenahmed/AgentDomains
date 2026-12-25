package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSignupHelper is not a test: TestSignupShowsTheKeyWhenItCannotBeSaved runs
// it in a process of its own, because a failing command ends with os.Exit.
func TestSignupHelper(t *testing.T) {
	api := os.Getenv("SIGNUP_HELPER_API")
	if api == "" {
		t.Skip("helper process only")
	}
	args := []string{"--api-url", api}
	if os.Getenv("SIGNUP_HELPER_JSON") != "" {
		args = append(args, "--json")
	}
	cmdSignup(args)
	os.Exit(0)
}

// The API shows a new account's key once. When the config file can't be written
// (a sandboxed agent, a read-only home) signup must still hand the key over.
func TestSignupShowsTheKeyWhenItCannotBeSaved(t *testing.T) {
	signups := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signups++
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"account_id":"acc_1","api_key":"adom_only_once","quota":0}`))
	}))
	defer srv.Close()

	// A home that is a file, not a folder: nothing can be created in it, even as root.
	home := filepath.Join(t.TempDir(), "home")
	if err := os.WriteFile(home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, asJSON := range []string{"", "1"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSignupHelper$")
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "AGENTDOMAINS_") && !strings.HasPrefix(kv, "AGENTDNS_") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, "HOME="+home, "USERPROFILE="+home, "SIGNUP_HELPER_API="+srv.URL, "SIGNUP_HELPER_JSON="+asJSON)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Errorf("json=%q: signup ended with %v: %s", asJSON, err, stderr.String())
		}
		if !strings.Contains(stdout.String(), "adom_only_once") {
			t.Errorf("json=%q: the key is not in the output: %q", asJSON, stdout.String())
		}
		if !strings.Contains(stderr.String(), "export AGENTDOMAINS_API_KEY=adom_only_once") {
			t.Errorf("json=%q: no word on how to use the key: %q", asJSON, stderr.String())
		}
		if asJSON != "" {
			var m map[string]any
			if err := json.Unmarshal(stdout.Bytes(), &m); err != nil {
				t.Errorf("--json output is not JSON: %v: %q", err, stdout.String())
			}
		}
	}
	if signups != 2 {
		t.Errorf("%d signups for 2 commands", signups)
	}
}
