package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tiny-tube/store"
)

func writeOrphanDir(t *testing.T, root, name, content string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data.bin"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestScanOrphansOnlyReportsAppDirectories(t *testing.T) {
	a := testApplication(t)
	if err := a.fs.Put(store.Meta{ID: "known", Title: "known", Status: "ready"}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(a.videoDir, "known"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeOrphanDir(t, a.videoDir, "orphan", "abc")
	writeOrphanDir(t, a.videoDir, ".staging-0123456789abcdef0123456789abcdef", "xyz")
	writeOrphanDir(t, a.videoDir, "lost+found", "keep me")
	oldStaging := writeOrphanDir(t, a.videoDir, ".staging-fedcba9876543210fedcba9876543210", "xyz")
	ancient := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(oldStaging, ancient, ancient); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(a.videoDir, "fresh")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		t.Fatal(err)
	}

	orphans, err := scanOrphans(a.videoDir, a.fs)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]orphanEntry{}
	for _, o := range orphans {
		byName[o.Name] = o
	}
	if _, ok := byName["known"]; ok {
		t.Fatal("video with metadata reported as orphan")
	}
	if _, ok := byName["lost+found"]; ok {
		t.Fatal("unrelated directory reported as orphan")
	}
	if o, ok := byName["orphan"]; !ok || o.Kind != "video" || !o.Deletable || o.Size == 0 {
		t.Fatalf("orphan video: %+v", o)
	}
	if o, ok := byName[".staging-0123456789abcdef0123456789abcdef"]; !ok || o.Kind != "staging" || o.Deletable {
		t.Fatalf("recent staging must stay protected: %+v", o)
	}
	if o, ok := byName[".staging-fedcba9876543210fedcba9876543210"]; !ok || o.Kind != "staging" || !o.Deletable {
		t.Fatalf("old staging: %+v", o)
	}
	if o, ok := byName["fresh"]; !ok || o.Deletable {
		t.Fatalf("recent directory must not be deletable: %+v", o)
	}
}

func TestAdminOrphanDeletionRequiresOldOrphan(t *testing.T) {
	a := testApplication(t)
	admin := testSession(t, a, "tester")
	orphan := writeOrphanDir(t, a.videoDir, "orphan", "abc")
	fresh := writeOrphanDir(t, a.videoDir, "fresh", "abc")
	now := time.Now()
	if err := os.Chtimes(fresh, now, now); err != nil {
		t.Fatal(err)
	}

	page := serve(t, a, "GET", "/admin/orphans", admin)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "orphan") {
		t.Fatalf("admin orphans page: %d", page.Code)
	}

	post := func(name string) *http.Response {
		t.Helper()
		r, err := http.NewRequest("POST", "/api/admin/orphans/delete", strings.NewReader(url.Values{"name": {name}}.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(admin)
		rec := httptest.NewRecorder()
		a.routes().ServeHTTP(rec, r)
		return rec.Result()
	}
	// A recent directory can appear in a stale form but must not be removed.
	resp := post("fresh")
	resp.Body.Close()
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("recent directory was deleted")
	}
	resp = post("orphan")
	resp.Body.Close()
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("orphan directory was not deleted")
	}
	// A path that never came from the scanner is rejected.
	resp = post("../outside")
	resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		t.Fatalf("invalid name: %d", resp.StatusCode)
	}
}
