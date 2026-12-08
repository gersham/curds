package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestNewerVersion(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"v0.20261209.0", "0.20261208.1", true},
		{"v0.20261208.2", "0.20261208.1", true},
		{"v0.20261208.1", "0.20261208.1", false},
		{"v0.20261204.2", "0.20261208.1", false},
		{"", "0.20261208.1", false},
		{"v1.2", "0.20261208.1", false},
	} {
		if got := newerVersion(tc.a, tc.b); got != tc.want {
			t.Errorf("newerVersion(%q, %q) = %v", tc.a, tc.b, got)
		}
	}
}

func TestCheckForUpdate(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	t.Setenv("CURDS_NO_UPDATE_CHECK", "")
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		json.NewEncoder(w).Encode(map[string]string{"tag_name": "v9.99999999.0"})
	}))
	defer srv.Close()
	old := latestReleaseURL
	latestReleaseURL = srv.URL
	defer func() { latestReleaseURL = old }()

	now := time.Now()
	var logs bytes.Buffer
	<-checkForUpdate(newLogger(&logs), now)
	path, _ := updateStatePath()
	var state updateState
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &state) != nil || state.Latest != "v9.99999999.0" {
		t.Fatalf("cache %s: %s %v", path, b, err)
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}

	// Within a day: no second request, but the cached release is announced.
	logs.Reset()
	<-checkForUpdate(newLogger(&logs), now.Add(time.Hour))
	if calls != 1 {
		t.Fatalf("checked again within a day: calls=%d", calls)
	}
	if !bytes.Contains(logs.Bytes(), []byte("curds.update_available")) {
		t.Fatalf("no notice: %s", logs.String())
	}

	// After a day: checks again.
	<-checkForUpdate(newLogger(&logs), now.Add(25*time.Hour))
	if calls != 2 {
		t.Fatalf("calls=%d after a day", calls)
	}

	t.Setenv("CURDS_NO_UPDATE_CHECK", "1")
	<-checkForUpdate(newLogger(&logs), now.Add(72*time.Hour))
	if calls != 2 {
		t.Fatalf("checked while disabled")
	}
}
