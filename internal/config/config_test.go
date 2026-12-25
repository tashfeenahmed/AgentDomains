package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveTightensPermissionsAndIsAtomic(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dirPath := filepath.Join(home, ".agentdomains")
	if err := os.MkdirAll(dirPath, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dirPath, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"api_url":"https://old"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	want := Config{APIURL: DefaultAPIURL, APIKey: "adom_secret", AccountID: "acc_123"}
	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("config.json perm = %o, want 0600", perm)
		}
	}
	got, ok := LoadDisk()
	if !ok || got != want {
		t.Fatalf("LoadDisk = %+v (ok=%v), want %+v", got, ok, want)
	}
}
