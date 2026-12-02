package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

// Operator-facing logs are plain text by default; LOG_FORMAT=json emits one
// JSON object per record for collectors. Every HTTP request carries a random
// request ID in the X-Request-ID response header and the access-log record.
const (
	logFormatText   = "text"
	logFormatJSON   = "json"
	requestIDHeader = "X-Request-ID"
)

type requestIDKey struct{}

// setupLogging installs the process logger. Empty values keep text/info.
func setupLogging(w io.Writer, format, level string) error {
	handler, err := newLogHandler(w, format, level)
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(handler))
	return nil
}

func newLogHandler(w io.Writer, format, level string) (slog.Handler, error) {
	minimum, err := parseLogLevel(level)
	if err != nil {
		return nil, err
	}
	options := &slog.HandlerOptions{Level: minimum}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", logFormatText:
		return slog.NewTextHandler(w, options), nil
	case logFormatJSON:
		return slog.NewJSONHandler(w, options), nil
	}
	return nil, fmt.Errorf("LOG_FORMAT must be %s or %s", logFormatText, logFormatJSON)
}

func parseLogLevel(level string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error")
}

// withRequestLog assigns a request ID and writes one access record. Successes
// for media segments and probes are skipped: metrics already count them and
// they would drown the log during playback.
func withRequestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		ctx := context.WithValue(r.Context(), requestIDKey{}, id)
		if id != "" {
			w.Header().Set(requestIDHeader, id)
		}
		tracked := &statusWriter{ResponseWriter: w}
		start := time.Now()
		next.ServeHTTP(tracked, r.WithContext(ctx))
		if quietRequest(r.URL.Path, tracked.status) {
			return
		}
		status := tracked.status
		if status == 0 {
			status = http.StatusOK
		}
		level := slog.LevelInfo
		if status >= http.StatusInternalServerError {
			level = slog.LevelError
		}
		// The path never includes the query string, so locked-list keys and
		// search terms stay out of the log.
		slog.Log(ctx, level, "http request",
			"request_id", id, "method", r.Method, "path", r.URL.Path,
			"status", status, "bytes", tracked.written,
			"duration_ms", time.Since(start).Milliseconds(), "remote", peerHost(r.RemoteAddr))
	})
}

func quietRequest(path string, status int) bool {
	if status >= http.StatusBadRequest {
		return false
	}
	return strings.HasPrefix(path, "/videos/") || strings.HasPrefix(path, "/assets/") ||
		path == "/healthz" || path == "/readyz"
}

func newRequestID() string {
	var entropy [8]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(entropy[:])
}

func requestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// peerHost drops the ephemeral port; forwarding headers are not trusted.
func peerHost(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}
