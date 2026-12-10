package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tiny-tube/store"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	statFixtureMaster = "#EXTM3U\n#EXT-X-VERSION:3\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=1\n480p/index.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=2\n720p/index.m3u8\n"
	statFixturePlaylist = "#EXTM3U\n#EXT-X-VERSION:3\n#EXTINF:6.000,\nseg000.ts\n" +
		"#EXTINF:6.000,\nseg001.ts\n#EXT-X-ENDLIST\n"
)

// buildStatFixture lays out two videos plus files the scanner must ignore:
//
//	vid-a: original, published HLS with two renditions, poster, storyboard,
//	       a leftover metadata temp file
//	vid-b: original only, with an abandoned .hls- staging directory
func buildStatFixture(t *testing.T, a *application) {
	t.Helper()
	for _, m := range []store.Meta{
		{
			ID: "vid-a", Title: "Alpha", Category: "Training", Status: "ready",
			Created: "2026-01-15T10:00:00Z", Original: "original.mp4",
			HLS: "hls-a/master.m3u8", AccessList: "list1", Views: 7,
		},
		{
			ID: "vid-b", Title: "Beta", Status: "failed",
			Created: "2025-11-02T08:00:00Z", Original: "original.mkv",
		},
	} {
		if err := a.fs.Put(m); err != nil {
			t.Fatal(err)
		}
	}

	dirA := filepath.Join(a.videoDir, "vid-a")
	writeTestFile(t, filepath.Join(dirA, "original.mp4"), strings.Repeat("o", 1000))
	writeTestFile(t, filepath.Join(dirA, "hls-a", "master.m3u8"), statFixtureMaster)
	writeTestFile(t, filepath.Join(dirA, "hls-a", "480p", "index.m3u8"), statFixturePlaylist)
	writeTestFile(t, filepath.Join(dirA, "hls-a", "480p", "seg000.ts"), strings.Repeat("s", 100))
	writeTestFile(t, filepath.Join(dirA, "hls-a", "480p", "seg001.ts"), strings.Repeat("s", 100))
	writeTestFile(t, filepath.Join(dirA, "hls-a", "720p", "index.m3u8"), statFixturePlaylist)
	writeTestFile(t, filepath.Join(dirA, "hls-a", "720p", "seg000.ts"), strings.Repeat("b", 200))
	writeTestFile(t, filepath.Join(dirA, "hls-a", "720p", "seg001.ts"), strings.Repeat("b", 200))
	writeTestFile(t, filepath.Join(dirA, "hls-a", "poster.jpg"), strings.Repeat("p", 40))
	writeTestFile(t, filepath.Join(dirA, "hls-a", "thumbnails.vtt"), "WEBVTT\n")
	writeTestFile(t, filepath.Join(dirA, ".meta-123.json"), "{}")

	dirB := filepath.Join(a.videoDir, "vid-b")
	writeTestFile(t, filepath.Join(dirB, "original.mkv"), strings.Repeat("m", 500))
	writeTestFile(t, filepath.Join(dirB, "subtitles", "track-en.vtt"), strings.Repeat("w", 60))
	writeTestFile(t, filepath.Join(dirB, ".hls-dead", "480p", "seg000.ts"), strings.Repeat("t", 300))
	// A second hls- directory is output nothing points at any more.
	writeTestFile(t, filepath.Join(dirB, "hls-old", "480p", "seg000.ts"), strings.Repeat("u", 400))

	// Unrelated files must not land in any video total.
	writeTestFile(t, filepath.Join(a.videoDir, "tiny-tube.db"), strings.Repeat("d", 99))
	writeTestFile(t, filepath.Join(a.videoDir, ".auth", "users", "tester.json"), "{}")
	writeTestFile(t, filepath.Join(a.videoDir, "orphan-x", "stray.bin"), strings.Repeat("x", 70))

	if _, prefix, hash, err := store.GenerateAccessKey(); err != nil {
		t.Fatal(err)
	} else if err := a.fs.PutAccessList(store.AccessList{ID: "list1", Name: "Team", Prefix: prefix, KeyHash: hash}); err != nil {
		t.Fatal(err)
	}
}

func TestScanLibraryStats(t *testing.T) {
	a := testApplication(t)
	buildStatFixture(t, a)
	videos, err := a.fs.List("")
	if err != nil {
		t.Fatal(err)
	}
	stats, err := scanLibraryStats(a.videoDir, videos, map[string]string{"list1": "Team"})
	if err != nil {
		t.Fatal(err)
	}

	byID := map[string]videoStat{}
	for _, v := range stats.Videos {
		byID[v.ID] = v
	}
	if len(byID) != 2 {
		t.Fatalf("videos = %d, want 2", len(byID))
	}

	a1 := byID["vid-a"]
	if a1.OriginalBytes != 1000 || a1.MetaBytes == 0 {
		t.Errorf("vid-a original/meta = %d/%d", a1.OriginalBytes, a1.MetaBytes)
	}
	if a1.Duration != 12 || a1.Segments != 2 {
		t.Errorf("vid-a duration/segments = %v/%d, want 12/2", a1.Duration, a1.Segments)
	}
	if a1.RenditionText != "480p, 720p" {
		t.Errorf("vid-a renditions = %q", a1.RenditionText)
	}
	if !a1.HasPoster || !a1.HasStoryboard {
		t.Error("vid-a should report poster and storyboard")
	}
	// master + two playlists + two 480p segments (100 each) + two 720p
	// segments (200 each) + poster 40 + vtt 6
	wantHLS := int64(len(statFixtureMaster) + len(statFixturePlaylist)*2 + 100 + 100 + 200 + 200 + 40 + len("WEBVTT\n"))
	if a1.HLSBytes != wantHLS {
		t.Errorf("vid-a hls bytes = %d, want %d", a1.HLSBytes, wantHLS)
	}
	if a1.TempBytes != 2 || a1.TempFiles != 1 {
		t.Errorf("vid-a temp = %d bytes/%d files", a1.TempBytes, a1.TempFiles)
	}
	if a1.OriginalFiles != 1 || a1.MetaFiles != 1 || a1.PlaylistFiles != 3 || a1.SegmentFiles != 4 ||
		a1.ImageFiles != 1 || a1.TrackFiles != 1 || a1.TempFiles != 1 {
		t.Errorf("vid-a file counts = %+v", a1)
	}
	for _, want := range []string{"1 mp4", "1 meta", "3 m3u8", "4 ts", "1 img", "1 vtt", "1 tmp"} {
		if !strings.Contains(a1.FileDetail, want) {
			t.Errorf("vid-a file detail %q missing %q", a1.FileDetail, want)
		}
	}

	b := byID["vid-b"]
	if b.OriginalBytes != 500 || b.HLSBytes != 0 {
		t.Errorf("vid-b original/hls = %d/%d", b.OriginalBytes, b.HLSBytes)
	}
	if b.SubtitlesBytes != 60 || stats.SubtitlesBytes != 60 {
		t.Errorf("vid-b subtitles = %d, total %d, want 60", b.SubtitlesBytes, stats.SubtitlesBytes)
	}
	if b.TempBytes != 300 || b.TempFiles != 1 {
		t.Errorf("vid-b temp = %d bytes/%d files", b.TempBytes, b.TempFiles)
	}
	if b.UnusedBytes != 400 || b.UnusedFiles != 1 {
		t.Errorf("vid-b unused = %d bytes/%d files", b.UnusedBytes, b.UnusedFiles)
	}
	if stats.UnusedBytes != 400 || stats.UnusedFiles != 1 {
		t.Errorf("unused totals = %d/%d", stats.UnusedBytes, stats.UnusedFiles)
	}

	if stats.TotalBytes != a1.TotalBytes+b.TotalBytes {
		t.Errorf("total bytes = %d", stats.TotalBytes)
	}
	if stats.OriginalBytes != 1500 || stats.Converted != 1 || stats.WithoutHLS != 1 {
		t.Errorf("totals original/converted/without = %d/%d/%d", stats.OriginalBytes, stats.Converted, stats.WithoutHLS)
	}
	if stats.TotalViews != 7 || stats.NeverViewed != 1 {
		t.Errorf("views = %d, never viewed = %d", stats.TotalViews, stats.NeverViewed)
	}

	if got := stats.ByStatus[0]; got.Label != "ready" || got.Count != 1 {
		t.Errorf("ready bucket = %+v", got)
	}
	if got := stats.ByStatus[3]; got.Label != "failed" || got.Count != 1 {
		t.Errorf("failed bucket = %+v", got)
	}
	if len(stats.ByContainer) != 2 {
		t.Errorf("containers = %+v", stats.ByContainer)
	}
	var total int
	for _, bucket := range stats.BySize {
		total += bucket.Count
	}
	if total != 2 {
		t.Errorf("size buckets cover %d videos, want 2", total)
	}
	if len(stats.ByMonth) != 2 || stats.ByMonth[0].Label != "2025-11" || stats.ByMonth[1].Label != "2026-01" {
		t.Errorf("months = %+v", stats.ByMonth)
	}
	if len(stats.ByList) != 2 {
		t.Fatalf("lists = %+v", stats.ByList)
	}
	if stats.ByList[0].Label != "Team" || stats.ByList[0].Count != 1 {
		t.Errorf("list buckets = %+v", stats.ByList)
	}
	if len(stats.TopViewed) != 1 || stats.TopViewed[0].ID != "vid-a" {
		t.Errorf("top viewed = %+v", stats.TopViewed)
	}
	if len(stats.Largest) != 2 || stats.Largest[0].ID != "vid-a" {
		t.Errorf("largest = %+v", stats.Largest)
	}
}

func TestReadHLSLegacyPlaylist(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "index.m3u8"),
		"#EXTM3U\n#EXT-X-VERSION:3\n#EXTINF:4.000,\nseg000.ts\n#EXT-X-ENDLIST\n")

	var v videoStat
	v.readHLS(dir, "index.m3u8")
	if v.Duration != 4 || v.Segments != 1 {
		t.Fatalf("legacy playlist = %v/%d, want 4/1", v.Duration, v.Segments)
	}

	// Legacy root-level HLS files count as output, including extras.
	legacy := videoStat{publishedDir: legacyRoot}
	legacy.addFile([]string{"poster.jpg"}, 10)
	legacy.addFile([]string{"seg001.ts"}, 20)
	legacy.addFile([]string{"subtitles", "track-en.vtt"}, 30)
	if !legacy.HasPoster || legacy.HLSBytes != 30 || legacy.SubtitlesBytes != 30 {
		t.Errorf("legacy classification = %+v", legacy)
	}

	// Paths that escape the video directory are never read.
	escaped := videoStat{Duration: 9}
	escaped.readHLS(dir, "../../outside/master.m3u8")
	if escaped.Duration != 9 {
		t.Errorf("escaping HLS path changed the stat: %+v", escaped)
	}
}

func TestPaginateStats(t *testing.T) {
	stats := libraryStats{}
	for i := 0; i < statsPageSize*2+5; i++ {
		stats.Videos = append(stats.Videos, videoStat{ID: fmt.Sprintf("v%02d", i)})
	}

	page := paginateStats(&stats, 2)
	if page.Page != 2 || page.Matches != len(stats.Videos) {
		t.Errorf("page = %+v", page)
	}
	if len(stats.Rows) != statsPageSize || stats.Rows[0].ID != "v20" {
		t.Errorf("page 2 rows = %d first %q", len(stats.Rows), stats.Rows[0].ID)
	}

	// Oversized pages clamp to the last page instead of returning nothing.
	page = paginateStats(&stats, 99)
	if page.Page != 3 || len(stats.Rows) != 5 || stats.Rows[0].ID != "v40" {
		t.Errorf("last page = %+v rows=%d", page, len(stats.Rows))
	}
	page = paginateStats(&stats, 0)
	if page.Page != 1 || len(stats.Rows) != statsPageSize {
		t.Errorf("page 0 = %+v rows=%d", page, len(stats.Rows))
	}
}

func TestAdminStatsPageRenders(t *testing.T) {
	a := testApplication(t)
	buildStatFixture(t, a)

	r := httptest.NewRequest("GET", "/admin/stats", nil)
	r.AddCookie(&http.Cookie{Name: languageCookieName, Value: "en"})
	r = r.WithContext(contextWithUser(r, &store.User{Username: "tester", Role: store.RoleAdmin, Active: true}))
	w := httptest.NewRecorder()
	a.handleAdminStats(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("stats page = %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{"Alpha", "Beta", "Download CSV", "Team", "480p, 720p", "Unused HLS", "Category"} {
		if !strings.Contains(body, want) {
			t.Errorf("stats page missing %q", want)
		}
	}

	// Greek rendering exercises the localized number and date helpers.
	r = httptest.NewRequest("GET", "/admin/stats", nil)
	r.AddCookie(&http.Cookie{Name: languageCookieName, Value: "el"})
	r = r.WithContext(contextWithUser(r, &store.User{Username: "tester", Role: store.RoleAdmin, Active: true}))
	w = httptest.NewRecorder()
	a.handleAdminStats(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Στατιστικά") {
		t.Fatalf("greek stats page = %d", w.Code)
	}
}

func TestAdminStatsCSV(t *testing.T) {
	a := testApplication(t)
	buildStatFixture(t, a)

	w := httptest.NewRecorder()
	a.handleAdminStatsCSV(w, httptest.NewRequest("GET", "/admin/stats.csv", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("csv = %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("Content-Disposition = %q", cd)
	}
	body := w.Body.String()
	if !strings.HasPrefix(body, "\ufeff") {
		t.Error("csv should start with a UTF-8 BOM")
	}
	lines := strings.Split(strings.TrimSpace(strings.TrimPrefix(body, "\ufeff")), "\n")
	if len(lines) != 3 {
		t.Fatalf("csv lines = %d, want header + 2 rows: %q", len(lines), body)
	}
	if !strings.HasPrefix(lines[0], "id,title,") {
		t.Errorf("csv header = %q", lines[0])
	}
	if !strings.Contains(lines[1], "vid-a") || !strings.Contains(lines[1], "Alpha") {
		t.Errorf("csv row = %q", lines[1])
	}
}

func TestAdminStatsPagination(t *testing.T) {
	a := testApplication(t)
	total := statsPageSize*2 + 3
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("pg%02d", i)
		if err := a.fs.Put(store.Meta{ID: id, Title: "Page " + id, Status: "ready", Original: "original.mp4"}); err != nil {
			t.Fatal(err)
		}
	}

	r := httptest.NewRequest("GET", "/admin/stats?page=2", nil)
	r.AddCookie(&http.Cookie{Name: languageCookieName, Value: "en"})
	r = r.WithContext(contextWithUser(r, &store.User{Username: "tester", Role: store.RoleAdmin, Active: true}))
	w := httptest.NewRecorder()
	a.handleAdminStats(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("stats page = %d", w.Code)
	}
	body := w.Body.String()
	start := strings.Index(body, `id="stats-all"`)
	end := strings.Index(body[start:], "</section>")
	if start < 0 || end < 0 {
		t.Fatal("all-videos section missing")
	}
	section := body[start : start+end]
	if got := strings.Count(section, `href="/watch?id=pg`); got != statsPageSize {
		t.Errorf("page 2 rows = %d, want %d", got, statsPageSize)
	}
	if strings.Contains(section, "Page pg00") {
		t.Error("the last video belongs to page 3, not page 2")
	}
	for _, link := range []string{`href="/admin/stats?page=1"`, `href="/admin/stats?page=3"`} {
		if !strings.Contains(body, link) {
			t.Errorf("pagination link %q missing", link)
		}
	}
}

func TestAdminStatsRequiresAdmin(t *testing.T) {
	a := testApplication(t)
	testUser(t, a, "viewer1", store.RoleViewer)
	h := a.routes()

	for _, path := range []string{"/admin/stats", "/admin/stats.csv"} {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(testSession(t, a, "viewer1"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s as viewer = %d, want 403", path, w.Code)
		}
	}
}
