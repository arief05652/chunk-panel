package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/validate"
)

type appView struct {
	store.App
	Hostname     string
	URL          string
	Running      bool
	StatusLabel  string
	RuntimeLabel string
	DepsJob      *appDepsView
}

func appStatusLabel(status string) (string, bool) {
	switch status {
	case "active", "activating", "reloading":
		return "Aktif", true
	case "inactive", "deactivating":
		return "Berhenti", false
	case "failed":
		return "Gagal", false
	case "unknown", "":
		return "Tidak diketahui", false
	default:
		return status, false
	}
}

func (s *Server) appViewFor(ctx context.Context, app store.App) appView {
	status, err := s.hosting.AppStatus(ctx, app.Username, app.Label)
	if err != nil {
		log.Printf("status app %s/%s: %v", app.Username, app.Label, err)
		status = "unknown"
	}
	label, running := appStatusLabel(status)
	hostname := app.Label + "." + s.cfg.Domain
	return appView{
		App:          app,
		Hostname:     hostname,
		URL:          "https://" + hostname,
		Running:      running,
		StatusLabel:  label,
		RuntimeLabel: runtimeLabel(app.Runtime, app.RuntimeVersion),
	}
}

func (s *Server) renderApps(c *gin.Context, user store.User, sess store.Session, status int, errMsg, formLabel, formWorkdir, formCommand, formRuntime, formRuntimeVersion, notice string) {
	apps, err := s.store.ListAppsByUser(c.Request.Context(), user.ID)
	if err != nil {
		log.Printf("list apps %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	subdomainUsed, err := s.store.CountSitesByUser(c.Request.Context(), user.ID)
	if err != nil {
		log.Printf("hitung subdomain %s: %v", user.Username, err)
		subdomainUsed = 0
	}
	views := make([]appView, 0, len(apps))
	for _, app := range apps {
		app.Username = user.Username
		view := s.appViewFor(c.Request.Context(), app)
		view.DepsJob = s.appDepsSnapshot(app.ID)
		views = append(views, view)
	}
	versions := s.hosting.RuntimeVersions()
	if formRuntime == "" {
		formRuntime = "node"
	}
	if formRuntimeVersion == "" {
		switch formRuntime {
		case "node":
			if len(versions.Node) > 0 {
				formRuntimeVersion = versions.Node[0]
			}
		case "python":
			if len(versions.Python) > 0 {
				formRuntimeVersion = versions.Python[0]
			}
		case "php":
			if len(versions.PHP) > 0 {
				formRuntimeVersion = versions.PHP[0]
			}
		}
	}
	s.render(c, status, "apps", pageData{
		Title:              "Aplikasi",
		User:               &user,
		CSRF:               sess.CSRF,
		Active:             "apps",
		Error:              errMsg,
		Notice:             notice,
		Domain:             s.cfg.Domain,
		Apps:               views,
		FormLabel:          formLabel,
		FormWorkdir:        formWorkdir,
		FormCommand:        formCommand,
		FormRuntime:        formRuntime,
		FormRuntimeVersion: formRuntimeVersion,
		NodeVersions:       versions.Node,
		PythonVersions:     versions.Python,
		SubdomainUsed:      subdomainUsed,
		SubdomainMax:       user.MaxSubdomains,
	})
}

func (s *Server) handleApps(c *gin.Context, user store.User, sess store.Session) {
	notice := ""
	switch c.Query("created") {
	case "1":
		notice = "Aplikasi berhasil dibuat dan dijalankan."
	case "deleted":
		notice = "Aplikasi dihapus. File working directory tetap disimpan."
	case "renamed":
		notice = "Subdomain aplikasi berhasil diganti."
	}
	if c.Query("started") == "1" {
		notice = "Aplikasi dijalankan."
	}
	if c.Query("stopped") == "1" {
		notice = "Aplikasi dihentikan."
	}
	if c.Query("restarted") == "1" {
		notice = "Aplikasi di-restart."
	}
	if c.Query("deps") == "started" {
		notice = "Install dependency dimulai. Status akan diperbarui otomatis."
	}
	s.renderApps(c, user, sess, http.StatusOK, "", "", "", "", "", "", notice)
}

func validAppCommand(command string) error {
	if command == "" {
		return errors.New("start command wajib diisi.")
	}
	if len(command) > 1024 || strings.ContainsAny(command, "\x00\r\n") {
		return errors.New("start command tidak valid.")
	}
	return nil
}

func runtimeVersionOptions(versions []string, runtime, version string) error {
	switch runtime {
	case "custom":
		if version != "" {
			return errors.New("Runtime custom tidak memakai versi.")
		}
		return nil
	case "node", "python", "php":
	default:
		return errors.New("Runtime harus Node.js, Python, PHP, atau Custom.")
	}
	if len(versions) == 0 {
		return fmt.Errorf("Runtime %s belum tersedia di server.", runtimeLabel(runtime, ""))
	}
	if version == "" {
		version = versions[0]
	}
	for _, available := range versions {
		if available == version {
			return nil
		}
	}
	return fmt.Errorf("Versi %s tidak tersedia di server.", runtimeLabel(runtime, ""))
}

func (s *Server) handleAppCreate(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	label := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("label")))
	rawWorkdir := strings.TrimSpace(c.Request.PostFormValue("workdir"))
	command := strings.TrimSpace(c.Request.PostFormValue("command"))
	runtime := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("runtime")))
	runtimeVersion := strings.TrimSpace(c.Request.PostFormValue("runtime_version"))
	if runtime == "" {
		runtime = "node"
	}
	if err := validate.SubdomainWithReserved(label, s.cfg.ReservedSubdomains); err != nil {
		s.renderApps(c, user, sess, http.StatusBadRequest, err.Error(), label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	}
	if err := validAppCommand(command); err != nil {
		s.renderApps(c, user, sess, http.StatusBadRequest, err.Error(), label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	}
	versions := s.hosting.RuntimeVersions()
	var available []string
	switch runtime {
	case "node":
		available = versions.Node
	case "python":
		available = versions.Python
	case "php":
		available = versions.PHP
	}
	if err := runtimeVersionOptions(available, runtime, runtimeVersion); err != nil {
		s.renderApps(c, user, sess, http.StatusBadRequest, err.Error(), label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	}
	if runtime != "custom" && runtimeVersion == "" {
		runtimeVersion = available[0]
	}

	useDefaultWorkdir := rawWorkdir == ""
	if useDefaultWorkdir {
		rawWorkdir = path.Join("apps", label)
	}
	workdir, err := files.CleanPath(rawWorkdir)
	if err != nil || workdir == "." || strings.ContainsAny(workdir, "\x00\r\n") {
		s.renderApps(c, user, sess, http.StatusBadRequest, "Working directory tidak valid.", label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	}

	ctx := c.Request.Context()
	count, err := s.store.CountSitesByUser(ctx, user.ID)
	if err != nil {
		log.Printf("hitung subdomain %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if count >= user.MaxSubdomains {
		s.renderApps(c, user, sess, http.StatusBadRequest, "Kuota subdomain sudah penuh. Minta admin menambah batas subdomain.", label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	conflict, err := s.dnsConflict(checkCtx, s.cfg.Domain, label)
	cancel()
	if err != nil {
		log.Printf("cek DNS %s.%s: %v", label, s.cfg.Domain, err)
	}
	if conflict {
		s.renderApps(c, user, sess, http.StatusConflict, "Subdomain sudah memiliki record DNS.", label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	}

	createdWorkdir := false
	fi, statErr := s.files.Stat(user.Username, workdir)
	switch {
	case statErr == nil:
		if !fi.IsDir() {
			s.renderApps(c, user, sess, http.StatusBadRequest, "Working directory bukan folder.", label, rawWorkdir, command, runtime, runtimeVersion, "")
			return
		}
	case os.IsNotExist(statErr) && useDefaultWorkdir:
		if err := s.files.Mkdir(user.Username, "apps"); err != nil && !os.IsExist(err) {
			s.renderApps(c, user, sess, http.StatusInternalServerError, "Gagal membuat folder aplikasi: "+fileErrorMessage(err), label, rawWorkdir, command, runtime, runtimeVersion, "")
			return
		}
		if err := s.files.Mkdir(user.Username, workdir); err != nil {
			if !os.IsExist(err) {
				s.renderApps(c, user, sess, http.StatusInternalServerError, "Gagal membuat working directory: "+fileErrorMessage(err), label, rawWorkdir, command, runtime, runtimeVersion, "")
				return
			}
		} else {
			createdWorkdir = true
		}
	case os.IsNotExist(statErr):
		s.renderApps(c, user, sess, http.StatusBadRequest, "Working directory tidak ditemukan. Buat foldernya dulu lewat File Manager.", label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	default:
		log.Printf("stat workdir %s %s: %v", user.Username, workdir, statErr)
		s.renderApps(c, user, sess, http.StatusInternalServerError, "Gagal memeriksa working directory.", label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	}

	app, err := s.store.CreateAppWithRuntime(ctx, user.ID, label, workdir, command, runtime, runtimeVersion, s.cfg.PortMin, s.cfg.PortMax)
	if err != nil {
		if createdWorkdir {
			_ = s.files.Remove(user.Username, workdir, true)
		}
		switch {
		case errors.Is(err, store.ErrConflict):
			s.renderApps(c, user, sess, http.StatusConflict, "Subdomain sudah dipakai.", label, rawWorkdir, command, runtime, runtimeVersion, "")
		case errors.Is(err, store.ErrNoPort):
			s.renderApps(c, user, sess, http.StatusConflict, "Port aplikasi habis. Hapus aplikasi lain atau ubah PORT_RANGE.", label, rawWorkdir, command, runtime, runtimeVersion, "")
		default:
			log.Printf("buat app %s: %v", label, err)
			c.String(http.StatusInternalServerError, "internal error")
		}
		return
	}

	if err := s.hosting.ApplyApp(ctx, user.Username, label, workdir, command, app.Port, runtime, runtimeVersion); err != nil {
		_ = s.hosting.DisableApp(ctx, user.Username, label)
		_ = s.store.DeleteSite(ctx, app.SiteID, user.ID)
		if createdWorkdir {
			_ = s.files.Remove(user.Username, workdir, true)
		}
		log.Printf("apply app %s/%s: %v", user.Username, label, err)
		s.renderApps(c, user, sess, http.StatusInternalServerError, "Gagal menyiapkan aplikasi: "+err.Error(), label, rawWorkdir, command, runtime, runtimeVersion, "")
		return
	}
	_ = s.store.SetAppStatus(ctx, app.ID, "active")
	c.Redirect(http.StatusSeeOther, "/apps?created=1")
}

func (s *Server) handleAppStart(c *gin.Context, user store.User, sess store.Session) {
	s.handleAppAction(c, user, sess, "start")
}

func (s *Server) handleAppStop(c *gin.Context, user store.User, sess store.Session) {
	s.handleAppAction(c, user, sess, "stop")
}

func (s *Server) handleAppRestart(c *gin.Context, user store.User, sess store.Session) {
	s.handleAppAction(c, user, sess, "restart")
}

func (s *Server) handleAppAction(c *gin.Context, user store.User, sess store.Session, action string) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		s.renderApps(c, user, sess, http.StatusBadRequest, "ID aplikasi tidak valid.", "", "", "", "", "", "")
		return
	}
	ctx := c.Request.Context()
	app, err := s.store.AppByIDForUser(ctx, id, user.ID)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		log.Printf("lookup app %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}

	switch action {
	case "start":
		err = s.hosting.StartApp(ctx, user.Username, app.Label)
	case "stop":
		err = s.hosting.StopApp(ctx, user.Username, app.Label)
	case "restart":
		err = s.hosting.RestartApp(ctx, user.Username, app.Label)
	default:
		err = errors.New("aksi tidak dikenal")
	}
	if err != nil {
		log.Printf("%s app %s/%s: %v", action, user.Username, app.Label, err)
		actionLabel := map[string]string{"start": "menjalankan", "stop": "menghentikan", "restart": "me-restart"}[action]
		s.renderApps(c, user, sess, http.StatusInternalServerError, "Gagal "+actionLabel+" aplikasi: "+err.Error(), "", "", "", "", "", "")
		return
	}
	status := "active"
	if action == "stop" {
		status = "inactive"
	}
	if err := s.store.SetAppStatus(ctx, app.ID, status); err != nil {
		log.Printf("simpan status app %d: %v", app.ID, err)
	}
	redirect := "/apps?" + map[string]string{"start": "started", "stop": "stopped", "restart": "restarted"}[action] + "=1"
	c.Redirect(http.StatusSeeOther, redirect)
}

func (s *Server) handleAppDelete(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		s.renderApps(c, user, sess, http.StatusBadRequest, "ID aplikasi tidak valid.", "", "", "", "", "", "")
		return
	}
	ctx := c.Request.Context()
	app, err := s.store.AppByIDForUser(ctx, id, user.ID)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		log.Printf("lookup app %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.hosting.DisableApp(ctx, user.Username, app.Label); err != nil {
		log.Printf("disable app %s/%s: %v", user.Username, app.Label, err)
		s.renderApps(c, user, sess, http.StatusInternalServerError, "Gagal menghentikan aplikasi: "+err.Error(), "", "", "", "", "", "")
		return
	}
	if err := s.store.DeleteSite(ctx, app.SiteID, user.ID); err != nil {
		log.Printf("hapus app %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	c.Redirect(http.StatusSeeOther, "/apps?deleted=1")
}

func (s *Server) handleAppLogs(c *gin.Context, user store.User, sess store.Session) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Query("id")), 10, 64)
	if err != nil || id <= 0 {
		c.String(http.StatusBadRequest, "ID aplikasi tidak valid.")
		return
	}
	ctx := c.Request.Context()
	app, err := s.store.AppByIDForUser(ctx, id, user.ID)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		log.Printf("lookup app %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	app.Username = user.Username
	view := s.appViewFor(ctx, app)
	logs, logErr := s.hosting.AppLogs(ctx, user.Username, app.Label, 100)
	errMsg := ""
	if logErr != nil {
		log.Printf("log app %s/%s: %v", user.Username, app.Label, logErr)
		errMsg = "Gagal membaca log aplikasi: " + logErr.Error()
	}
	s.render(c, http.StatusOK, "app_logs", pageData{
		Title:  "Log " + app.Label,
		User:   &user,
		CSRF:   sess.CSRF,
		Active: "apps",
		Error:  errMsg,
		LogApp: &view,
		Logs:   logs,
	})
}

func (s *Server) serveAppSite(w http.ResponseWriter, r *http.Request, site store.Site) {
	app, err := s.store.AppBySiteID(r.Context(), site.ID)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("lookup app site %s: %v", site.Label, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if app.OwnerDisabled {
		http.NotFound(w, r)
		return
	}
	if app.Port < 1 || app.Port > 65535 {
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
		return
	}
	target := &url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort("127.0.0.1", strconv.Itoa(app.Port)),
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("proxy app %s: %v", site.Label, err)
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
	}
	proxy.ServeHTTP(w, r)
}
