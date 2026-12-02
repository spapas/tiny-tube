package main

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"tiny-tube/store"
)

// Interrupted uploads or crashes can leave directories under VIDEO_DIR that no
// metadata row references. They are never served, because media serving is
// metadata-gated, but they still consume disk. The admin page lists them and
// deletes only entries the operator confirms.
//
//	VIDEO_DIR/
//	  <id>/            <- metadata exists: a video
//	  <orphan-id>/     <- no metadata: listed here
//	  .staging-<hex>/  <- chunk staging without metadata: listed here
const (
	// orphanMinAge protects uploads and conversions that are still being
	// written but have not published metadata yet.
	orphanMinAge  = time.Hour
	maxOrphanRows = 200
)

type orphanEntry struct {
	Name      string
	Kind      string
	ModTime   time.Time
	Modified  string
	Size      int64
	Deletable bool
}

// scanOrphans compares directory names with metadata records. Unknown names
// are ignored so unrelated deployment directories are never offered for
// deletion.
func scanOrphans(root string, s store.Store) ([]orphanEntry, error) {
	items, err := s.List("")
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(items))
	for _, m := range items {
		known[m.ID] = true
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var orphans []orphanEntry
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || known[name] {
			continue
		}
		kind := orphanKind(name)
		if kind == "" {
			continue
		}
		// Staging directories can belong to a slow but active chunked upload,
		// so they need the same age as the startup cleanup before deletion.
		minAge := orphanMinAge
		if kind == "staging" {
			minAge = maxStagingAge
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		size, err := dirUsage(filepath.Join(root, name))
		if err != nil {
			size = 0 // size is informational; the entry stays listed
		}
		orphans = append(orphans, orphanEntry{
			Name: name, Kind: kind, ModTime: info.ModTime(), Size: size,
			Modified:  info.ModTime().UTC().Format(time.RFC3339Nano),
			Deletable: time.Since(info.ModTime()) >= minAge,
		})
	}
	sort.Slice(orphans, func(i, j int) bool { return orphans[i].ModTime.Before(orphans[j].ModTime) })
	if len(orphans) > maxOrphanRows {
		orphans = orphans[:maxOrphanRows]
	}
	return orphans, nil
}

// orphanKind accepts only names this application could have created.
func orphanKind(name string) string {
	switch {
	case strings.HasPrefix(name, ".staging-"):
		return "staging"
	case store.ValidID(name):
		return "video"
	}
	return ""
}

func (a *application) handleAdminOrphans(w http.ResponseWriter, r *http.Request) {
	data, err := a.adminData(r, "orphans")
	if err != nil {
		a.serverError(w, "admin data", err)
		return
	}
	orphans, err := scanOrphans(a.videoDir, a.fs)
	if err != nil {
		a.serverError(w, "scan orphans", err)
		return
	}
	data["Orphans"] = orphans
	a.renderPage(w, r, adminOrphansTmpl, data)
}

func (a *application) handleAdminOrphansDelete(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeAPIError(w, r, http.StatusBadRequest, "error.invalidForm")
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	// Re-scan instead of trusting the submitted path: only an entry that is
	// still an orphan, old enough and inside VIDEO_DIR can be removed.
	orphans, err := scanOrphans(a.videoDir, a.fs)
	if err != nil {
		a.serverError(w, "scan orphans", err)
		return
	}
	var target *orphanEntry
	for i := range orphans {
		if orphans[i].Name == name {
			target = &orphans[i]
			break
		}
	}
	if target == nil || !target.Deletable {
		adminRedirectError(w, r, "/admin/orphans", "error.orphanUnavailable")
		return
	}
	if err := os.RemoveAll(filepath.Join(a.videoDir, target.Name)); err != nil {
		a.serverError(w, "remove orphan", err)
		return
	}
	a.audit(r, auditOrphanDelete, target.Name, target.Kind)
	adminRedirectNotice(w, r, "/admin/orphans", "notice.orphanDeleted")
}
