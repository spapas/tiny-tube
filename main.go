package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
)

func init() {
	// HLS mime types missing on plain Windows Go installs
	_ = mime.AddExtensionType(".m3u8", "application/vnd.apple.mpegurl")
	_ = mime.AddExtensionType(".ts", "video/mp2t")
	_ = mime.AddExtensionType(".vtt", "text/vtt; charset=utf-8")
}

func main() {
	loadDotEnv(".env")
	if err := setupLogging(os.Stderr, os.Getenv("LOG_FORMAT"), os.Getenv("LOG_LEVEL")); err != nil {
		fmt.Fprintln(os.Stderr, "logging:", err)
		os.Exit(1)
	}
	if err := requirePatchedGo(runtime.Version()); err != nil {
		slog.Error("unsupported Go toolchain", "err", err)
		os.Exit(1)
	}
	cfg, err := loadConfig()
	if err != nil {
		slog.Error("invalid configuration", "err", err)
		os.Exit(1)
	}
	if os.Getenv("UPLOAD_USER") != "" || os.Getenv("UPLOAD_PASS") != "" {
		slog.Warn("UPLOAD_USER/UPLOAD_PASS are obsolete; login uses ADMIN_USER/ADMIN_PASS and managed users")
	}
	if !cfg.CookieSecure && !cfg.loopbackOnly() {
		slog.Warn("COOKIE_SECURE=false on a network listener; enable it behind HTTPS or session cookies may travel in clear text")
	}
	a, err := newApplication(cfg)
	if err != nil {
		slog.Error("start application", "err", err)
		os.Exit(1)
	}
	defer func() {
		if err := a.close(); err != nil {
			slog.Error("close metadata", "err", err)
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a.startWorkers(ctx)
	a.startBackupScheduler(ctx)
	server := a.httpServer()
	metrics := a.metricsServer()
	if metrics != nil {
		// Bind before serving so a bad METRICS_ADDR fails startup.
		ln, err := net.Listen("tcp", a.cfg.MetricsAddr)
		if err != nil {
			slog.Error("bind metrics listener", "addr", a.cfg.MetricsAddr, "err", err)
			os.Exit(1)
		}
		a.startMetricsRefresh(ctx)
		go func() {
			slog.Info("metrics listener started", "addr", ln.Addr().String(), "path", metricsPath)
			if err := metrics.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("metrics server", "err", err)
			}
		}()
	}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if metrics != nil {
			_ = metrics.Shutdown(shutdownCtx)
		}
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Error("HTTP shutdown", "err", err)
			server.Close()
		}
	}()
	slog.Info("Tiny Tube started", "addr", cfg.address(), "video_dir", a.videoDir, "ffmpeg", a.ffmpegBin, "version", appVersion)
	err = server.ListenAndServe()
	stop()
	<-shutdownDone
	a.workers.Wait()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("HTTP server", "err", err)
		os.Exit(1)
	}
}
