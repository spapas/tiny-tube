package main

import (
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tiny-tube/store"
)

// Admin area: service overview plus local user, role and API key
// management on separate pages. LDAP users are provisioned on first login;
// all role grants happen here.

func (a *application) adminData(r *http.Request, section string) (map[string]any, error) {
	users, err := a.fs.ListUsers()
	if err != nil {
		return nil, err
	}
	videos, err := a.fs.List("")
	if err != nil {
		return nil, err
	}
	byStatus := map[string]int{}
	for _, m := range videos {
		byStatus[m.Status]++
	}
	keys, err := a.fs.ListAPIKeys()
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"Page": "admin", "Title": "admin.title", "AdminSection": section,
		"Users": users, "VideoTotal": len(videos), "ByStatus": byStatus,
		"StorageOK": checkWritable(a.videoDir) == nil, "MetadataOK": true,
		"FFmpeg": a.ffmpegBin, "Error": r.URL.Query().Get("error"),
		"Notice": r.URL.Query().Get("notice"), "APIKeys": keys,
	}, nil
}

func (a *application) handleAdmin(w http.ResponseWriter, r *http.Request) {
	data, err := a.adminData(r, "overview")
	if err != nil {
		a.serverError(w, "admin data", err)
		return
	}
	// adminData already read metadata above; success means it is readable.
	data["ConversionStatuses"] = []string{"queued", "processing", "failed"}
	videoFree, videoErr := availableDiskBytes(a.videoDir)
	data["VideoFree"], data["VideoFreeOK"] = videoFree, videoErr == nil
	videoUsed, usedErr := dirUsage(a.videoDir)
	data["VideoUsed"], data["VideoUsedOK"] = videoUsed, usedErr == nil
	data["QuotaBytes"] = a.cfg.QuotaBytes
	backupDir, lastBackup, lastBackupErr := a.backupStatus()
	data["BackupDir"], data["LastBackup"], data["LastBackupError"] = backupDir, lastBackup, lastBackupErr
	if a.cfg.Store != "fs" && filepath.Dir(a.cfg.DBPath) != a.videoDir {
		dbFree, dbErr := availableDiskBytes(filepath.Dir(a.cfg.DBPath))
		data["SeparateDB"], data["DBFree"], data["DBFreeOK"] = true, dbFree, dbErr == nil
	}
	a.renderPage(w, r, adminTmpl, data)
}

func (a *application) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	data, err := a.adminData(r, "users")
	if err != nil {
		a.serverError(w, "admin data", err)
		return
	}
	a.renderPage(w, r, adminUsersTmpl, data)
}

func (a *application) handleAdminUserNew(w http.ResponseWriter, r *http.Request) {
	data, err := a.adminData(r, "user-new")
	if err != nil {
		a.serverError(w, "admin data", err)
		return
	}
	a.renderPage(w, r, adminUserNewTmpl, data)
}

func (a *application) handleAdminKeys(w http.ResponseWriter, r *http.Request) {
	data, err := a.adminData(r, "keys")
	if err != nil {
		a.serverError(w, "admin data", err)
		return
	}
	a.renderPage(w, r, adminKeysTmpl, data)
}

func (a *application) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	data, err := a.adminData(r, "audit")
	if err != nil {
		a.serverError(w, "admin data", err)
		return
	}
	entries, err := a.fs.ListAudit(store.AuditPageSize)
	if err != nil {
		a.serverError(w, "audit log", err)
		return
	}
	data["AuditEntries"] = entries
	a.renderPage(w, r, adminAuditTmpl, data)
}

// conversionRow adds the live in-memory percentage to a persisted record.
type conversionRow struct {
	store.Meta
	Progress int
}

func (a *application) handleAdminConversions(w http.ResponseWriter, r *http.Request) {
	data, err := a.adminData(r, "conversions")
	if err != nil {
		a.serverError(w, "admin data", err)
		return
	}
	videos, err := a.fs.List("")
	if err != nil {
		a.serverError(w, "list videos", err)
		return
	}
	// Newest conversions first; the page is bounded like the library.
	sort.Slice(videos, func(i, j int) bool { return videos[i].Created > videos[j].Created })
	const maxConversionRows = 200
	if len(videos) > maxConversionRows {
		videos = videos[:maxConversionRows]
	}
	var queued, processing, failed []conversionRow
	for _, m := range videos {
		if m.Status != "queued" && m.Status != "processing" && m.Status != "failed" {
			continue
		}
		row := conversionRow{Meta: m}
		if m.Status == "processing" {
			row.Progress = a.conversionProgress(m.ID)
		}
		switch m.Status {
		case "queued":
			queued = append(queued, row)
		case "processing":
			processing = append(processing, row)
		case "failed":
			failed = append(failed, row)
		}
	}
	data["QueuedVideos"] = queued
	data["ProcessingVideos"] = processing
	data["FailedVideos"] = failed
	a.renderPage(w, r, adminConversionsTmpl, data)
}

func (a *application) parseAdminForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeAPIError(w, r, http.StatusBadRequest, "error.invalidForm")
		return false
	}
	if !store.ValidUsername(r.PostForm.Get("username")) {
		writeAPIError(w, r, http.StatusBadRequest, "error.invalidUsername")
		return false
	}
	return true
}

func adminRedirectNotice(w http.ResponseWriter, r *http.Request, target, notice string) {
	http.Redirect(w, r, target+"?notice="+url.QueryEscape(notice), http.StatusSeeOther)
}

func adminRedirectError(w http.ResponseWriter, r *http.Request, target, notice string) {
	http.Redirect(w, r, target+"?error="+url.QueryEscape(notice), http.StatusSeeOther)
}

// lastAdminStanding reports whether removing admin rights from username would
// leave no active administrator.
func (a *application) lastAdminStanding(except string) (bool, error) {
	users, err := a.fs.ListUsers()
	if err != nil {
		return false, err
	}
	for _, u := range users {
		if u.IsAdmin() && u.Active && u.Username != except {
			return false, nil
		}
	}
	return true, nil
}

func (a *application) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	a.userMu.Lock()
	defer a.userMu.Unlock()
	if !a.parseAdminForm(w, r) {
		return
	}
	username := r.PostForm.Get("username")
	role := r.PostForm.Get("role")
	password := r.PostForm.Get("password")
	if !store.ValidRole(role) {
		adminRedirectError(w, r, "/admin/users", "error.unknownRole")
		return
	}
	if strings.TrimSpace(password) == "" {
		adminRedirectError(w, r, "/admin/users", "error.passwordRequired")
		return
	}
	if err := validatePassword(username, password); err != nil {
		adminRedirectError(w, r, "/admin/users", "error.weakPassword")
		return
	}
	if _, err := a.fs.GetUser(username); err == nil {
		adminRedirectError(w, r, "/admin/users", "error.userExists")
		return
	} else if !os.IsNotExist(err) {
		a.apiServerError(w, r, "read user", err)
		return
	}
	hash, err := hashPassword(password)
	if err != nil {
		a.apiServerError(w, r, "hash password", err)
		return
	}
	display := strings.TrimSpace(r.PostForm.Get("display"))
	if display == "" {
		display = username
	}
	if err := a.fs.PutUser(store.User{
		Username: username, DisplayName: display, PasswordHash: hash,
		AuthSource: store.AuthLocal, Role: role, Active: true,
	}); err != nil {
		a.apiServerError(w, r, "create user", err)
		return
	}
	slog.Info("admin created user", "admin", currentUser(r).Username, "user", username, "role", role)
	a.audit(r, auditUserCreate, username, role)
	adminRedirectNotice(w, r, "/admin/users", "notice.userCreated")
}

func (a *application) handleAdminSetRole(w http.ResponseWriter, r *http.Request) {
	a.userMu.Lock()
	defer a.userMu.Unlock()
	if !a.parseAdminForm(w, r) {
		return
	}
	username, role := r.PostForm.Get("username"), r.PostForm.Get("role")
	if !store.ValidRole(role) {
		adminRedirectError(w, r, "/admin/users", "error.unknownRole")
		return
	}
	me := currentUser(r).Username
	if username == me && role != store.RoleAdmin {
		adminRedirectError(w, r, "/admin/users", "error.ownAdminRole")
		return
	}
	u, err := a.fs.GetUser(username)
	if err != nil {
		if os.IsNotExist(err) {
			adminRedirectError(w, r, "/admin/users", "error.userNotFound")
			return
		}
		a.apiServerError(w, r, "read user", err)
		return
	}
	if u.IsAdmin() && role != store.RoleAdmin {
		if last, err := a.lastAdminStanding(username); err != nil {
			a.apiServerError(w, r, "count administrators", err)
			return
		} else if last {
			adminRedirectError(w, r, "/admin/users", "error.lastAdmin")
			return
		}
	}
	u.Role = role
	if err := a.fs.PutUser(u); err != nil {
		a.apiServerError(w, r, "update role", err)
		return
	}
	slog.Info("admin set role", "admin", me, "user", username, "role", role)
	a.audit(r, auditUserRole, username, role)
	adminRedirectNotice(w, r, "/admin/users", "notice.roleUpdated")
}

func (a *application) handleAdminSetActive(w http.ResponseWriter, r *http.Request) {
	a.userMu.Lock()
	defer a.userMu.Unlock()
	if !a.parseAdminForm(w, r) {
		return
	}
	username := r.PostForm.Get("username")
	active := r.PostForm.Get("active") == "1"
	me := currentUser(r).Username
	if username == me && !active {
		adminRedirectError(w, r, "/admin/users", "error.ownDeactivate")
		return
	}
	u, err := a.fs.GetUser(username)
	if err != nil {
		if os.IsNotExist(err) {
			adminRedirectError(w, r, "/admin/users", "error.userNotFound")
			return
		}
		a.apiServerError(w, r, "read user", err)
		return
	}
	if u.IsAdmin() && !active {
		if last, err := a.lastAdminStanding(username); err != nil {
			a.apiServerError(w, r, "count administrators", err)
			return
		} else if last {
			adminRedirectError(w, r, "/admin/users", "error.lastAdmin")
			return
		}
	}
	u.Active = active
	if err := a.fs.PutUser(u); err != nil {
		a.apiServerError(w, r, "update user", err)
		return
	}
	if !active {
		_ = a.fs.DeleteUserSessions(username)
	}
	slog.Info("admin changed activity", "admin", me, "user", username, "active", active)
	state := "inactive"
	if active {
		state = "active"
	}
	a.audit(r, auditUserActive, username, state)
	adminRedirectNotice(w, r, "/admin/users", "notice.userUpdated")
}

func (a *application) handleAdminSetPassword(w http.ResponseWriter, r *http.Request) {
	a.userMu.Lock()
	defer a.userMu.Unlock()
	if !a.parseAdminForm(w, r) {
		return
	}
	username, password := r.PostForm.Get("username"), r.PostForm.Get("password")
	if strings.TrimSpace(password) == "" {
		adminRedirectError(w, r, "/admin/users", "error.passwordRequired")
		return
	}
	u, err := a.fs.GetUser(username)
	if err != nil {
		if os.IsNotExist(err) {
			adminRedirectError(w, r, "/admin/users", "error.userNotFound")
			return
		}
		a.apiServerError(w, r, "read user", err)
		return
	}
	if u.AuthSource != store.AuthLocal {
		adminRedirectError(w, r, "/admin/users", "error.ldapPassword")
		return
	}
	if err := validatePassword(username, password); err != nil {
		adminRedirectError(w, r, "/admin/users", "error.weakPassword")
		return
	}
	hash, err := hashPassword(password)
	if err != nil {
		a.apiServerError(w, r, "hash password", err)
		return
	}
	u.PasswordHash = hash
	if err := a.fs.PutUser(u); err != nil {
		a.apiServerError(w, r, "update password", err)
		return
	}
	_ = a.fs.DeleteUserSessions(username)
	slog.Info("admin reset password", "admin", currentUser(r).Username, "user", username)
	a.audit(r, auditUserPassword, username, "")
	adminRedirectNotice(w, r, "/admin/users", "notice.passwordReset")
}

func (a *application) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	a.userMu.Lock()
	defer a.userMu.Unlock()
	if !a.parseAdminForm(w, r) {
		return
	}
	username := r.PostForm.Get("username")
	me := currentUser(r).Username
	if username == me {
		adminRedirectError(w, r, "/admin/users", "error.ownDelete")
		return
	}
	u, err := a.fs.GetUser(username)
	if err != nil {
		if os.IsNotExist(err) {
			adminRedirectError(w, r, "/admin/users", "error.userNotFound")
			return
		}
		a.apiServerError(w, r, "read user", err)
		return
	}
	if u.IsAdmin() {
		if last, err := a.lastAdminStanding(username); err != nil {
			a.apiServerError(w, r, "count administrators", err)
			return
		} else if last {
			adminRedirectError(w, r, "/admin/users", "error.lastAdmin")
			return
		}
	}
	_ = a.fs.DeleteUserSessions(username)
	if err := a.fs.DeleteUser(username); err != nil {
		a.apiServerError(w, r, "delete user", err)
		return
	}
	slog.Info("admin deleted user", "admin", me, "user", username)
	a.audit(r, auditUserDelete, username, "")
	adminRedirectNotice(w, r, "/admin/users", "notice.userDeleted")
}
