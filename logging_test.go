package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func captureLogs(t *testing.T, format string) (*bytes.Buffer, func()) {
	t.Helper()
	var out bytes.Buffer
	handler, err := newLogHandler(&out, format, "debug")
	if err != nil {
		t.Fatal(err)
	}
	previous := slog.Default()
	slog.SetDefault(slog.New(handler))
	return &out, func() { slog.SetDefault(previous) }
}

func TestJSONLogHandler(t *testing.T) {
	out, restore := captureLogs(t, logFormatJSON)
	defer restore()
	slog.Error("conversion failed", "video", "abc", "err", "boom")

	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &record); err != nil {
		t.Fatalf("not one JSON record: %q %v", out.String(), err)
	}
	if record["level"] != "ERROR" || record["msg"] != "conversion failed" ||
		record["video"] != "abc" || record["err"] != "boom" {
		t.Fatalf("record: %v", record)
	}
	if _, ok := record["time"]; !ok {
		t.Fatal("record has no timestamp")
	}
}

func TestLogFormatAndLevelValidation(t *testing.T) {
	if _, err := newLogHandler(&bytes.Buffer{}, "xml", "info"); err == nil {
		t.Fatal("unknown format accepted")
	}
	if _, err := newLogHandler(&bytes.Buffer{}, "text", "verbose"); err == nil {
		t.Fatal("unknown level accepted")
	}
	if _, err := newLogHandler(&bytes.Buffer{}, "", ""); err != nil {
		t.Fatalf("defaults rejected: %v", err)
	}
}

func TestRequestLogAddsIDAndHidesQuery(t *testing.T) {
	out, restore := captureLogs(t, logFormatJSON)
	defer restore()
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := requestID(r.Context()); len(got) != 16 {
			t.Errorf("request ID in context: %q", got)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("ok"))
	})
	rec := httptest.NewRecorder()
	withRequestLog(next).ServeHTTP(rec, httptest.NewRequest("GET", "/watch?id=v&key=lt-secret", nil))

	if id := rec.Header().Get(requestIDHeader); len(id) != 16 {
		t.Fatalf("response request ID: %q", id)
	}
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &record); err != nil {
		t.Fatalf("access record: %q %v", out.String(), err)
	}
	if record["status"] != float64(201) || record["path"] != "/watch" || record["bytes"] != float64(2) {
		t.Fatalf("access record: %v", record)
	}
	if strings.Contains(out.String(), "lt-secret") {
		t.Fatal("query string leaked into the log")
	}
}

func TestRequestLogSkipsMediaSuccessButNotErrors(t *testing.T) {
	out, restore := captureLogs(t, logFormatJSON)
	defer restore()
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("segment")) })
	withRequestLog(ok).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/videos/abc/hls-1/480p/seg000.ts", nil))
	if out.Len() != 0 {
		t.Fatalf("media success logged: %q", out.String())
	}
	missing := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	withRequestLog(missing).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/videos/abc/secret.ts", nil))
	if !strings.Contains(out.String(), `"status":404`) {
		t.Fatalf("media error not logged: %q", out.String())
	}
}
