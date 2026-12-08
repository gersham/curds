package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Once a day curds asks GitHub for its latest release. The lookup runs in the
// background and never delays a run: it refreshes a small cache file, and each
// run prints a notice when the cached release is newer than this binary.
// CURDS_NO_UPDATE_CHECK=1 turns it off.

var (
	latestReleaseURL = "https://api.github.com/repos/gersham/curds/releases/latest"
	updateInterval   = 24 * time.Hour
)

const upgradeCommand = "go install github.com/gersham/curds/cmd/curds@latest"

type updateState struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
}

func updateStatePath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "curds", "update-check.json"), nil
}

// checkForUpdate prints a notice from the cached result and, when the cache is
// older than a day, starts a background refresh. The returned channel closes
// when that refresh finishes (immediately when none runs); main does not wait.
func checkForUpdate(logger *logfmtLogger, now time.Time) <-chan struct{} {
	done := make(chan struct{})
	if os.Getenv("CURDS_NO_UPDATE_CHECK") != "" {
		close(done)
		return done
	}
	path, err := updateStatePath()
	if err != nil {
		close(done)
		return done
	}
	var state updateState
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &state)
	}
	if newerVersion(state.Latest, version) {
		logger.info("curds.update_available", "current", version, "latest", state.Latest)
		fmt.Fprintf(os.Stderr, "curds %s is available (you have %s): %s\n", strings.TrimPrefix(state.Latest, "v"), version, upgradeCommand)
	}
	if now.Sub(state.CheckedAt) < updateInterval {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		latest, err := fetchLatestRelease()
		if err != nil {
			logger.info("curds.update_check_failed", "err", err.Error())
			return
		}
		b, _ := json.Marshal(updateState{CheckedAt: now, Latest: latest})
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			_ = os.WriteFile(path, b, 0o644)
		}
	}()
	return done
}

func fetchLatestRelease() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "curds/"+version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch latest release: status %d", resp.StatusCode)
	}
	var body struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("decode latest release: %w", err)
	}
	if body.TagName == "" {
		return "", fmt.Errorf("latest release has no tag")
	}
	return body.TagName, nil
}

// newerVersion reports whether CalVer a (v0.YYYYMMDD.N, "v" optional) is newer
// than b. Unparseable versions are never newer.
func newerVersion(a, b string) bool {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
