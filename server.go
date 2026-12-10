package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tiny-tube/store"
)

type application struct {
	cfg                 config
	videoDir, ffmpegBin string
	fs                  store.Store
	wake                chan struct{}
	claimMu             sync.Mutex
	workers             sync.WaitGroup
	runFFmpeg           func(context.Context, string, []string) error
	activeJobs          map[string]*conversionJob
	deleting            map[string]bool
	authRequests        *authLimiter
	listSignKey         [32]byte
	viewMu              sync.Mutex
	viewSeen            map[string]time.Time
	viewOrder           []viewEntry
	viewNext            int
	mediaRoot           *os.Root
	mediaServer         http.Handler
	accessMu            sync.RWMutex
	accessCache         map[string]string
	userMu              sync.Mutex
	backupMu            sync.Mutex
	lastBackup          string
	lastBackupErr       string
	metrics             *metrics
}

type conversionJob struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	// Progress is ephemeral: it lives only while the job is active and is
	// never written to metadata.
	percent  atomic.Int32
	duration atomic.Uint64 // math.Float64bits of the source duration in seconds
}

func newApplication(cfg config) (*application, error) {
	if cfg.AuthRequestsPerMinute == 0 {
		cfg.AuthRequestsPerMinute = 60
	}
	if cfg.UploadTimeoutSeconds == 0 {
		cfg.UploadTimeoutSeconds = 1800
	}
	if cfg.TranscodeTimeoutSeconds == 0 {
		cfg.TranscodeTimeoutSeconds = 1800
	}
	root, err := filepath.Abs(cfg.VideoDir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	if err = checkWritable(root); err != nil {
		return nil, err
	}
	// A backup inside the media tree would copy itself on every run.
	if cfg.BackupDir != "" {
		backupDir, err := filepath.Abs(cfg.BackupDir)
		if err != nil {
			return nil, err
		}
		if withinPath(root, backupDir) {
			return nil, fmt.Errorf("BACKUP_DIR must be outside VIDEO_DIR")
		}
		cfg.BackupDir = backupDir
	}
	bin, err := resolveFFmpeg(cfg.FFmpegBin)
	if err != nil {
		return nil, err
	}
	a := &application{cfg: cfg, videoDir: root, ffmpegBin: bin, wake: make(chan struct{}, cfg.TranscodeWorkers), activeJobs: make(map[string]*conversionJob), deleting: make(map[string]bool), viewSeen: make(map[string]time.Time), accessCache: make(map[string]string), metrics: newMetrics()}
	a.authRequests = newAuthLimiter(cfg.AuthRequestsPerMinute)
	if _, err := rand.Read(a.listSignKey[:]); err != nil {
		return nil, err
	}
	switch cfg.Store {
	case "fs":
		a.fs = store.NewFS(root)
		// Retain privacy for a SQLite database left behind after switching to FS.
		dbPath := cfg.DBPath
		if dbPath == "" {
			dbPath = filepath.Join(root, "tiny-tube.db")
		}
		a.cfg.DBPath, err = filepath.Abs(dbPath)
		if err != nil {
			return nil, err
		}
	case "sqlite", "":
		dbPath := cfg.DBPath
		if dbPath == "" {
			dbPath = filepath.Join(root, "tiny-tube.db")
		}
		a.cfg.DBPath, err = filepath.Abs(dbPath)
		if err != nil {
			return nil, err
		}
		db, err := store.NewSQLite(root, a.cfg.DBPath)
		if err != nil {
			return nil, err
		}
		a.fs = db
		if count, err := store.ImportFS(db, root); err != nil {
			db.Close()
			return nil, err
		} else if count > 0 {
			slog.Info("imported legacy metadata records", "count", count)
		}
	default:
		return nil, fmt.Errorf("STORE must be sqlite or fs")
	}
	// Open the media root once and reuse the handler; os.Root is safe for
	// concurrent use, so per-request opens are unnecessary.
	a.mediaRoot, err = os.OpenRoot(root)
	if err != nil {
		a.close()
		return nil, err
	}
	a.mediaServer = http.StripPrefix("/videos/", http.FileServer(http.FS(publicMediaFS{root: a.mediaRoot, privatePaths: func() []string { return privateMediaPaths(a.cfg.DBPath) }})))
	a.runFFmpeg = execFFmpeg
	if err = a.recoverJobs(); err != nil {
		a.close()
		return nil, err
	}
	pruneStaleUploads(root)
	if err = a.ensureAdmin(); err != nil {
		a.close()
		return nil, err
	}
	return a, nil
}

func (a *application) close() error {
	var err error
	if closer, ok := a.fs.(interface{ Close() error }); ok {
		err = closer.Close()
	}
	if a.mediaRoot != nil {
		err = errors.Join(err, a.mediaRoot.Close())
	}
	return err
}

func checkWritable(root string) error {
	f, err := os.CreateTemp(root, ".ready-*")
	if err != nil {
		return err
	}
	name := f.Name()
	closeErr := f.Close()
	removeErr := os.Remove(name)
	return errors.Join(closeErr, removeErr)
}

func (a *application) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /language", a.handleLanguage)
	mux.HandleFunc("GET /assets/i18n/{language}", serveTranslations)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := checkWritable(a.videoDir); err != nil {
			slog.Error("storage readiness", "err", err)
			http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := store.CheckMetadata(a.fs); err != nil {
			slog.Error("metadata readiness", "err", err)
			http.Error(w, "metadata unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.Handle("GET /{$}", a.withUser(http.HandlerFunc(a.handleList)))
	mux.Handle("GET /watch", a.withUser(http.HandlerFunc(a.handleWatch)))
	mux.Handle("GET /view_list", a.withUser(http.HandlerFunc(a.handleViewList)))
	mux.Handle("GET /upload", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lists, ok := a.accessListsForForm(w, r)
		if !ok {
			return
		}
		a.renderPage(w, r, uploadTmpl, map[string]any{"Page": "upload", "Title": "upload.title", "MaxUploadBytes": a.cfg.MaxUploadBytes, "AccessLists": lists})
	})))))
	mux.Handle("POST /api/upload", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleUpload)))))
	mux.Handle("POST /api/uploads", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleUploadInit)))))
	mux.Handle("GET /api/uploads/{id}", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleUploadStatus)))))
	mux.Handle("POST /api/uploads/{id}/chunk", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleUploadChunk)))))
	mux.Handle("POST /api/uploads/{id}/complete", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleUploadComplete)))))
	mux.Handle("GET /edit", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleEditPage)))))
	mux.Handle("POST /api/edit", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleEdit)))))
	mux.Handle("POST /api/transcode/retry", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleRetryTranscode)))))
	mux.Handle("POST /api/subtitles/upload", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleSubtitleUpload)))))
	mux.Handle("POST /api/subtitles/delete", a.limited(a.withUser(a.requireEditor(http.HandlerFunc(a.handleSubtitleDelete)))))
	mux.Handle("POST /api/delete", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleDelete)))))
	mux.Handle("GET /login", a.withUser(http.HandlerFunc(a.handleLoginPage)))
	mux.Handle("POST /login", a.limited(a.withUser(http.HandlerFunc(a.handleLogin))))
	mux.Handle("POST /api/login", a.limited(http.HandlerFunc(a.handleAPILogin)))
	mux.Handle("POST /logout", a.withUser(http.HandlerFunc(a.handleLogout)))
	mux.Handle("GET /admin", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdmin)))))
	mux.Handle("GET /admin/lists", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminLists)))))
	mux.Handle("GET /admin/users", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminUsers)))))
	mux.Handle("GET /admin/users/new", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminUserNew)))))
	mux.Handle("GET /admin/keys", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminKeys)))))
	mux.Handle("GET /admin/audit", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminAudit)))))
	mux.Handle("GET /admin/conversions", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminConversions)))))
	mux.Handle("GET /admin/stats", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminStats)))))
	mux.Handle("GET /admin/stats.csv", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminStatsCSV)))))
	mux.Handle("GET /admin/orphans", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminOrphans)))))
	mux.Handle("POST /api/admin/orphans/delete", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminOrphansDelete)))))
	mux.Handle("POST /api/admin/users/create", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminCreateUser)))))
	mux.Handle("POST /api/admin/users/role", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminSetRole)))))
	mux.Handle("POST /api/admin/users/active", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminSetActive)))))
	mux.Handle("POST /api/admin/users/password", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminSetPassword)))))
	mux.Handle("POST /api/admin/users/delete", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminDeleteUser)))))
	mux.Handle("POST /api/admin/users/keys/create", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminCreateKey)))))
	mux.Handle("POST /api/admin/users/keys/revoke", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminRevokeKey)))))
	mux.Handle("POST /api/admin/lists/create", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminCreateList)))))
	mux.Handle("POST /api/admin/lists/rename", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminRenameList)))))
	mux.Handle("POST /api/admin/lists/rotate", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminRotateList)))))
	mux.Handle("POST /api/admin/lists/delete", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminDeleteList)))))
	mux.Handle("GET /playlist", a.withUser(http.HandlerFunc(a.handlePlaylist)))
	mux.Handle("GET /admin/playlists", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminPlaylists)))))
	mux.Handle("GET /admin/playlists/edit", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminPlaylistEdit)))))
	mux.Handle("POST /api/admin/playlists/create", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminCreatePlaylist)))))
	mux.Handle("POST /api/admin/playlists/rename", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminRenamePlaylist)))))
	mux.Handle("POST /api/admin/playlists/delete", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handleAdminDeletePlaylist)))))
	mux.Handle("POST /api/admin/playlists/items/add", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handlePlaylistAddItem)))))
	mux.Handle("POST /api/admin/playlists/items/remove", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handlePlaylistRemoveItem)))))
	mux.Handle("POST /api/admin/playlists/items/move", a.limited(a.withUser(a.requireAdmin(http.HandlerFunc(a.handlePlaylistMoveItem)))))
	mux.Handle("GET /api/videos", a.withUser(http.HandlerFunc(a.handleAPIVideos)))
	mux.Handle("GET /api/video", a.withUser(http.HandlerFunc(a.handleAPIVideo)))
	mux.HandleFunc("GET /videos/", a.serveVideo)
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(staticFiles()))))
	return withRequestLog(localizedHTTP(a.withMetrics(secureHTTP(mux)), a.cfg.DefaultLanguage))
}

func render(w http.ResponseWriter, tmpl *template.Template, data any) {
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		slog.Error("render template", "template", tmpl.Name(), "err", err)
		http.Error(w, translate(w.Header().Get("Content-Language"), "error.render"), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.Error("write page", "err", err)
	}
}

func (a *application) serverError(w http.ResponseWriter, operation string, err error) {
	slog.Error(operation, "err", err)
	http.Error(w, translate(w.Header().Get("Content-Language"), "error.internal"), http.StatusInternalServerError)
}

// wantsJSON reports whether the client prefers a JSON REST response over the
// browser HTML/redirect behavior. Explicit ?format=json wins; otherwise any
// Accept header mentioning application/json opts in. Browsers sending
// text/html keep the existing redirects.
func wantsJSON(r *http.Request) bool {
	if r.URL.Query().Get("format") == "json" {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// JSON errors/identifiers keep their existing language; metadata may contain
	// user text in any language, independent of the interface preference.
	w.Header().Del("Content-Language")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write JSON", "err", err)
	}
}

// writeAPIError mirrors http.Error but returns {"error": msg} for JSON clients.
func writeAPIError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if wantsJSON(r) {
		writeJSON(w, code, map[string]string{"error": translate(defaultLanguage, msg)})
		return
	}
	http.Error(w, translate(requestLanguage(r), msg), code)
}

func (a *application) apiServerError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	slog.Error(operation, "err", err)
	writeAPIError(w, r, http.StatusInternalServerError, "error.internal")
}

// GET /api/videos?q=&category= — public JSON mirror of the library page,
// so API clients (including LLMs) can list videos and poll conversion status.
// Locked videos stay invisible without their list key (?key=lt-...) or an
// unlock cookie; editors and administrators (session or API key) see all.
func (a *application) handleAPIVideos(w http.ResponseWriter, r *http.Request) {
	p, ok := a.queryLibrary(w, r, true, false)
	if !ok {
		return
	}
	items := make([]apiVideoMeta, len(p.Items))
	for i, m := range p.Items {
		items[i] = a.apiVideo(m)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total": p.Total, "count": len(p.Items), "filtered": p.Matches,
		"page": p.Page, "page_size": p.PageSize, "pages": max(1, (p.Matches+p.PageSize-1)/p.PageSize),
		"q": r.URL.Query().Get("q"), "category": r.URL.Query().Get("category"), "sort": librarySort(r), "items": items,
	})
}

// apiVideoMeta is persisted metadata plus the live conversion percentage.
// Progress is only kept in memory, so it never reaches meta.json or SQLite.
type apiVideoMeta struct {
	store.Meta
	Progress int `json:"progress,omitempty"`
}

func (a *application) apiVideo(m store.Meta) apiVideoMeta {
	out := apiVideoMeta{Meta: m}
	if m.Status == "processing" {
		out.Progress = a.conversionProgress(m.ID)
	}
	return out
}

// GET /api/video?id= — JSON metadata for one video. Locked videos answer
// 404 without their key, like missing ones, so existence stays unconfirmed.
func (a *application) handleAPIVideo(w http.ResponseWriter, r *http.Request) {
	m, err := a.fs.Get(r.URL.Query().Get("id"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrInvalid) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		} else {
			a.apiServerError(w, r, "read video", err)
		}
		return
	}
	if !a.canView(m, r, a.resolveGrants(w, r)) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, a.apiVideo(m))
}

func (a *application) handleList(w http.ResponseWriter, r *http.Request) {
	p, ok := a.queryLibrary(w, r, false, false)
	if ok {
		a.renderLibrary(w, r, p)
	}
}

func (a *application) handleWatch(w http.ResponseWriter, r *http.Request) {
	m, err := a.fs.Get(r.URL.Query().Get("id"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrInvalid) {
			http.NotFound(w, r)
		} else {
			a.serverError(w, "read video", err)
		}
		return
	}
	grants := a.resolveGrants(w, r)
	if !a.canView(m, r, grants) {
		http.NotFound(w, r)
		return
	}
	m.Views = a.countView(r, m.ID, m.Views)
	data := map[string]any{"Page": "watch", "Title": m.Title, "Video": m}
	if m.Status == "processing" {
		data["Progress"] = a.conversionProgress(m.ID)
	}
	data["CanRetryTranscode"] = a.ffmpegBin != "" && canQueueTranscode(m)
	if m.HLS != "" {
		thumbs := filepath.ToSlash(filepath.Join(filepath.Dir(filepath.FromSlash(m.HLS)), "thumbnails.vtt"))
		if info, err := os.Stat(filepath.Join(a.videoDir, m.ID, filepath.FromSlash(thumbs))); err == nil && info.Size() > 0 {
			data["Thumbnails"] = thumbs
		}
	}
	if playlistID := strings.TrimSpace(r.URL.Query().Get("playlist")); playlistID != "" {
		if prev, next := a.playlistNeighbors(w, r, playlistID, m.ID); prev != nil || next != nil {
			data["PrevVideo"], data["NextVideo"], data["PlaylistID"] = prev, next, playlistID
		}
	}
	if u := currentUser(r); u != nil && u.CanEdit() {
		if history, err := a.fs.ViewHistory(m.ID, 14); err != nil {
			slog.Warn("view history", "video", m.ID, "err", err)
		} else {
			data["ViewStats"] = fillStatDays(history, 14)
		}
	}
	if tracks, err := a.subtitleTracks(m.ID); err != nil {
		slog.Warn("read subtitles", "video", m.ID, "err", err)
	} else {
		data["Subtitles"] = tracks
	}
	if m.AccessList != "" {
		w.Header().Set("Cache-Control", "no-store")
		if l, err := a.fs.GetAccessList(m.AccessList); err == nil {
			data["LockedListName"] = l.Name
		}
		// Keep the presented key available so the page can share a
		// working link; cookie-only visitors share via /view_list.
		if raw := r.URL.Query().Get("key"); raw != "" {
			if l, ok := a.findListByKey(raw); ok && l.ID == m.AccessList {
				data["ListKey"] = raw
			}
		}
	}
	a.renderPage(w, r, watchTmpl, data)
}
