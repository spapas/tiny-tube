package main

import (
	"encoding/json"
	"strings"
	"testing"

	"tiny-tube/store"
)

func TestParseFFmpegDuration(t *testing.T) {
	cases := []struct {
		line   string
		want   float64
		wantOK bool
	}{
		{"  Duration: 00:01:23.45, start: 0.000000, bitrate: 500 kb/s", 83.45, true},
		{"    Duration: 00:00:10.00, start: 0.0", 10, true},
		{"stream 0: Duration: 01:00:00.00", 3600, true},
		{"frame=10", 0, false},
	}
	for _, c := range cases {
		got, ok := parseFFmpegDuration(c.line)
		if ok != c.wantOK || (ok && got != c.want) {
			t.Fatalf("%q: got %v %v, want %v %v", c.line, got, ok, c.want, c.wantOK)
		}
	}
}

func TestParseFFmpegOutTime(t *testing.T) {
	cases := []struct {
		line   string
		want   float64
		wantOK bool
	}{
		{"out_time=00:00:41.500000", 41.5, true},
		{"out_time=01:02:03.000000", 3723, true},
		{"out_time=N/A", 0, false},
		{"frame=10", 0, false},
	}
	for _, c := range cases {
		got, ok := parseFFmpegOutTime(c.line)
		if ok != c.wantOK || (ok && got != c.want) {
			t.Fatalf("%q: got %v %v, want %v %v", c.line, got, ok, c.want, c.wantOK)
		}
	}
}

func TestConversionProgressIsMonotonic(t *testing.T) {
	job := &conversionJob{}
	job.setDuration(100)
	job.reportOutTime(50)
	if got := job.percent.Load(); got != 45 {
		t.Fatalf("half way: %d", got)
	}
	job.reportOutTime(10) // concurrent output may report earlier timestamps
	if got := job.percent.Load(); got != 45 {
		t.Fatalf("progress moved backwards: %d", got)
	}
	job.reportOutTime(1000)
	if got := job.percent.Load(); got != 99 {
		t.Fatalf("progress not clamped: %d", got)
	}
	job.percent.Store(0)
	job.setDuration(0)
	job.reportOutTime(5) // unknown duration leaves progress alone
	if got := job.percent.Load(); got != 0 {
		t.Fatalf("progress without duration: %d", got)
	}
}

func TestAPIVideoReportsLiveProgress(t *testing.T) {
	a := testApplication(t)
	if err := a.fs.Put(store.Meta{ID: "p", Title: "p", Status: "processing", Original: "original.mp4"}); err != nil {
		t.Fatal(err)
	}
	a.claimMu.Lock()
	a.activeJobs["p"] = &conversionJob{}
	a.activeJobs["p"].setPercent(42)
	a.claimMu.Unlock()

	w := serve(t, a, "GET", "/api/video?id=p")
	if w.Code != 200 {
		t.Fatalf("api: %d %s", w.Code, w.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["progress"] != float64(42) {
		t.Fatalf("progress: %v", got["progress"])
	}

	// Progress is live state only: a finished video reports no percentage.
	a.claimMu.Lock()
	delete(a.activeJobs, "p")
	a.claimMu.Unlock()
	got = nil
	if err := json.Unmarshal(serve(t, a, "GET", "/api/video?id=p").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if _, exists := got["progress"]; exists {
		t.Fatalf("finished video exposed progress: %v", got)
	}
}

func TestAdminConversionsShowsProgress(t *testing.T) {
	a := testApplication(t)
	if err := a.fs.Put(store.Meta{ID: "p", Title: "p", Status: "processing", Original: "original.mp4"}); err != nil {
		t.Fatal(err)
	}
	a.claimMu.Lock()
	a.activeJobs["p"] = &conversionJob{}
	a.activeJobs["p"].setPercent(64)
	a.claimMu.Unlock()
	page := serve(t, a, "GET", "/admin/conversions", testSession(t, a, "tester"))
	if page.Code != 200 || !strings.Contains(page.Body.String(), "64%") {
		t.Fatalf("admin conversions without progress: %d", page.Code)
	}
}

func TestWatchPageShowsProgress(t *testing.T) {
	a := testApplication(t)
	if err := a.fs.Put(store.Meta{ID: "p", Title: "p", Status: "processing", Original: "original.mp4"}); err != nil {
		t.Fatal(err)
	}
	a.claimMu.Lock()
	a.activeJobs["p"] = &conversionJob{}
	a.activeJobs["p"].setPercent(37)
	a.claimMu.Unlock()
	page := serve(t, a, "GET", "/watch?id=p")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "37%") {
		t.Fatalf("watch page without progress: %d", page.Code)
	}
}
