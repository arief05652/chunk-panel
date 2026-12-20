package web

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/system"
)

var _ siteHosting = (*system.Manager)(nil)

type siteHosting interface {
	RunSiteCommand(ctx context.Context, username, label, phpVersion, command string) (string, error)
	InstallSiteDependencies(ctx context.Context, username, label, phpVersion string) (string, error)
	PrepareSite(ctx context.Context, username, label, phpVersion, framework string) (string, error)
	ApplySiteServices(ctx context.Context, username, label, phpVersion string, queue, scheduler bool) error
	RemoveSiteServices(ctx context.Context, username, label string) error
	SiteServiceLogs(ctx context.Context, username, label, kind string, lines int, since time.Time) (string, error)
	SitePHPStatus(ctx context.Context, username, phpVersion string) (string, error)
	StopSitePHP(ctx context.Context, username, phpVersion string) error
	RestartSitePHP(ctx context.Context, username, phpVersion string) error
	SitePHPLogs(ctx context.Context, username, phpVersion string, lines int, since time.Time, fpmOffset int64) (string, error)
}

type siteLogMark struct {
	Since         time.Time
	FPMOffset     int64
	LaravelOffset int64
}

func siteLogMarkKey(userID, siteID int64, kind string) string {
	return strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(siteID, 10) + ":" + kind
}

func (s *Server) siteLogMark(userID, siteID int64, kind string) (siteLogMark, bool) {
	s.siteLogMu.Lock()
	defer s.siteLogMu.Unlock()
	mark, ok := s.siteLogMarks[siteLogMarkKey(userID, siteID, kind)]
	return mark, ok
}

func (s *Server) setSiteLogMark(userID, siteID int64, kind string, mark siteLogMark) {
	s.siteLogMu.Lock()
	defer s.siteLogMu.Unlock()
	if s.siteLogMarks == nil {
		s.siteLogMarks = map[string]siteLogMark{}
	}
	s.siteLogMarks[siteLogMarkKey(userID, siteID, kind)] = mark
}

type siteDetailView struct {
	Site           store.Site
	Hostname       string
	URL            string
	FrameworkLabel string
	BaseRoot       string
	IsPHP          bool
	IsLaravel      bool
	CanPrepare     bool
	PHPActive      bool
	PHPStatus      string
	Job            *appDepsView
	LogKind        string
	LogFresh       bool
	Logs           string
	LaravelLogs    string
}

func (s *Server) siteJobSnapshot(id int64) *appDepsView {
	s.siteJobsMu.Lock()
	defer s.siteJobsMu.Unlock()
	job := s.siteJobs[id]
	if job == nil {
		return nil
	}
	view := &appDepsView{
		Running: job.Running,
		Done:    job.Done,
		Error:   job.Error,
		Message: job.Message,
		Log:     job.Log,
	}
	if !job.StartedAt.IsZero() {
		view.StartedAt = job.StartedAt.Local().Format("02 Jan 2006 15:04:05")
	}
	if !job.FinishedAt.IsZero() {
		view.FinishedAt = job.FinishedAt.Local().Format("02 Jan 2006 15:04:05")
	}
	return view
}

func (s *Server) startSiteJob(site store.Site, user store.User, runningMessage string, fn func(context.Context) (string, error)) error {
	s.siteJobsMu.Lock()
	if s.siteJobs == nil {
		s.siteJobs = map[int64]*appDepsJob{}
	}
	if job := s.siteJobs[site.ID]; job != nil && job.Running {
		s.siteJobsMu.Unlock()
		return errors.New("proses untuk situs ini masih berjalan.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	job := &appDepsJob{Running: true, Message: runningMessage, StartedAt: s.now(), Cancel: cancel}
	s.siteJobs[site.ID] = job
	s.siteJobsMu.Unlock()

	go func() {
		defer cancel()
		output, err := fn(ctx)
		if len(output) > 8192 {
			output = output[len(output)-8192:]
		}
		finished := s.now()
		s.siteJobsMu.Lock()
		job.Running = false
		job.Done = true
		job.FinishedAt = finished
		job.Log = strings.TrimSpace(output)
		if err != nil {
			job.Error = err.Error()
			job.Message = "Gagal: " + err.Error()
		} else {
			job.Message = "Selesai."
		}
		s.siteJobsMu.Unlock()
	}()
	return nil
}

func (s *Server) renderSiteDetail(c *gin.Context, user store.User, sess store.Session, status int, site store.Site, errMsg, notice string) {
	view := siteDetailView{
		Site:           site,
		Hostname:       site.Label + "." + s.cfg.Domain,
		URL:            "https://" + site.Label + "." + s.cfg.Domain,
		FrameworkLabel: frameworkLabel(site.Framework, site.Type),
		BaseRoot:       "sites/" + site.Label,
		IsPHP:          site.Type == "php",
		IsLaravel:      site.Framework == "laravel",
		CanPrepare:     site.Framework == "laravel" || site.Framework == "codeigniter4" || site.Framework == "codeigniter3",
		Job:            s.siteJobSnapshot(site.ID),
	}
	if site.Type == "php" {
		view.PHPActive = site.Enabled
		if site.Enabled {
			view.PHPStatus = "active"
		} else {
			view.PHPStatus = "inactive"
		}
	}
	if logKind := c.Query("log"); logKind == "queue" || logKind == "scheduler" || logKind == "php" {
		view.LogKind = logKind
		mark, hasMark := s.siteLogMark(user.ID, site.ID, logKind)
		view.LogFresh = hasMark
		if h, ok := s.hosting.(siteHosting); ok {
			var logs string
			var err error
			if logKind == "php" {
				logs, err = h.SitePHPLogs(c.Request.Context(), user.Username, site.PHPVersion, 100, mark.Since, mark.FPMOffset)
			} else {
				logs, err = h.SiteServiceLogs(c.Request.Context(), user.Username, site.Label, logKind, 120, mark.Since)
			}
			if err != nil {
				view.Logs = "Gagal membaca log: " + err.Error()
			} else {
				view.Logs = logs
			}
		}
		if logKind == "php" && site.Framework == "laravel" {
			laravelLogs, err := s.readLaravelLog(user, site, 100, mark.LaravelOffset)
			if err != nil {
				view.LaravelLogs = "Gagal membaca log Laravel: " + err.Error()
			} else {
				view.LaravelLogs = laravelLogs
			}
		}
	}
	if c.Query("job") == "started" {
		notice = "Perintah dijalankan di background. Status akan diperbarui otomatis."
	}
	if c.Query("log_closed") == "1" {
		notice = "Log ditutup. Riwayat lama dibersihkan dari tampilan."
	}
	if notice == "" {
		switch c.Query("control") {
		case "stopped":
			notice = "Situs dihentikan. Proses background dibatalkan."
		case "restarted":
			notice = "Situs dijalankan kembali."
		}
	}
	s.render(c, status, "site_detail", pageData{
		Title:      "Kelola " + site.Label,
		User:       &user,
		CSRF:       sess.CSRF,
		Active:     "sites",
		Error:      errMsg,
		Notice:     notice,
		SiteDetail: &view,
	})
}

func (s *Server) siteForRequest(c *gin.Context, user store.User, id int64) (store.Site, bool) {
	site, err := s.store.SiteByIDForUser(c.Request.Context(), id, user.ID)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return store.Site{}, false
	}
	if err != nil {
		log.Printf("lookup site %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return store.Site{}, false
	}
	if site.Type == "app" {
		c.String(http.StatusBadRequest, "Gunakan menu Aplikasi untuk mengelola app.")
		return store.Site{}, false
	}
	return site, true
}

func (s *Server) handleSiteDetail(c *gin.Context, user store.User, sess store.Session) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Query("id")), 10, 64)
	if err != nil || id <= 0 {
		c.String(http.StatusBadRequest, "ID situs tidak valid.")
		return
	}
	site, ok := s.siteForRequest(c, user, id)
	if !ok {
		return
	}
	s.renderSiteDetail(c, user, sess, http.StatusOK, site, "", "")
}

var siteArtisanActions = map[string]string{
	"key-generate":   "php artisan key:generate --force",
	"migrate":        "php artisan migrate --force",
	"storage-link":   "php artisan storage:link",
	"optimize":       "php artisan optimize",
	"optimize-clear": "php artisan optimize:clear",
}

func (s *Server) handleSiteAction(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		s.renderSites(c, user, sess, http.StatusBadRequest, "ID situs tidak valid.", "", "static", "", "static", "", "")
		return
	}
	site, ok := s.siteForRequest(c, user, id)
	if !ok {
		return
	}
	action := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("action")))
	h, ok := s.hosting.(siteHosting)
	if !ok {
		s.renderSiteDetail(c, user, sess, http.StatusInternalServerError, site, "Fitur aksi situs tidak tersedia.", "")
		return
	}
	if site.Type != "php" {
		s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, "Aksi ini hanya untuk situs PHP.", "")
		return
	}
	var running string
	var fn func(context.Context) (string, error)
	switch action {
	case "composer":
		running = "Menjalankan composer install..."
		fn = func(ctx context.Context) (string, error) {
			return h.InstallSiteDependencies(ctx, user.Username, site.Label, site.PHPVersion)
		}
	case "prepare":
		running = "Menyiapkan folder writable..."
		fn = func(ctx context.Context) (string, error) {
			return h.PrepareSite(ctx, user.Username, site.Label, site.PHPVersion, site.Framework)
		}
	case "artisan":
		artisanAction := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("artisan_action")))
		command, ok := siteArtisanActions[artisanAction]
		if !ok {
			s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, "Aksi artisan tidak dikenal.", "")
			return
		}
		running = "Menjalankan " + command + "..."
		fn = func(ctx context.Context) (string, error) {
			return h.RunSiteCommand(ctx, user.Username, site.Label, site.PHPVersion, command)
		}
	case "command":
		command := strings.TrimSpace(c.Request.PostFormValue("command"))
		if command == "" || len(command) > 2048 || strings.ContainsAny(command, "\x00\r\n") {
			s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, "Perintah tidak valid.", "")
			return
		}
		if isLongRunningSiteCommand(command) {
			msg := "Jangan jalankan php artisan serve atau php -S lewat panel. Situs sudah dilayani di https://" + site.Label + "." + s.cfg.Domain + "."
			s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, msg, "")
			return
		}
		running = "Menjalankan perintah..."
		fn = func(ctx context.Context) (string, error) {
			return h.RunSiteCommand(ctx, user.Username, site.Label, site.PHPVersion, command)
		}
	default:
		s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, "Aksi situs tidak dikenal.", "")
		return
	}
	if err := s.startSiteJob(site, user, running, fn); err != nil {
		s.renderSiteDetail(c, user, sess, http.StatusConflict, site, err.Error(), "")
		return
	}
	c.Redirect(http.StatusSeeOther, "/sites/detail?id="+strconv.FormatInt(site.ID, 10)+"&job=started")
}

func isLongRunningSiteCommand(command string) bool {
	lower := strings.ToLower(strings.Join(strings.Fields(command), " "))
	return strings.Contains(lower, "artisan serve") || strings.Contains(lower, "php -s")
}

func (s *Server) handleSiteServices(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		c.String(http.StatusBadRequest, "ID situs tidak valid.")
		return
	}
	site, ok := s.siteForRequest(c, user, id)
	if !ok {
		return
	}
	service := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("service")))
	enabled := c.Request.PostFormValue("enabled") == "1"
	if site.Type != "php" || service != "queue" && service != "scheduler" {
		s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, "Layanan situs tidak valid.", "")
		return
	}
	queue, scheduler := site.QueueEnabled, site.SchedulerEnabled
	if service == "queue" {
		queue = enabled
	} else {
		scheduler = enabled
	}
	h, ok := s.hosting.(siteHosting)
	if !ok {
		s.renderSiteDetail(c, user, sess, http.StatusInternalServerError, site, "Fitur layanan situs tidak tersedia.", "")
		return
	}
	if err := h.ApplySiteServices(c.Request.Context(), user.Username, site.Label, site.PHPVersion, queue, scheduler); err != nil {
		s.renderSiteDetail(c, user, sess, http.StatusInternalServerError, site, "Gagal mengubah layanan situs: "+err.Error(), "")
		return
	}
	if err := s.store.UpdateSiteServices(c.Request.Context(), site.ID, user.ID, queue, scheduler); err != nil {
		log.Printf("simpan layanan situs %d: %v", site.ID, err)
		s.renderSiteDetail(c, user, sess, http.StatusInternalServerError, site, "Layanan berubah tetapi status gagal disimpan.", "")
		return
	}
	c.Redirect(http.StatusSeeOther, "/sites/detail?id="+strconv.FormatInt(site.ID, 10)+"&services=1")
}

func (s *Server) handleSiteControl(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		c.String(http.StatusBadRequest, "ID situs tidak valid.")
		return
	}
	site, ok := s.siteForRequest(c, user, id)
	if !ok {
		return
	}
	if site.Type != "php" {
		s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, "Kontrol layanan hanya untuk situs PHP.", "")
		return
	}
	action := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("action")))
	var enabled bool
	switch action {
	case "stop":
		enabled = false
	case "restart":
		enabled = true
	default:
		s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, "Aksi layanan situs tidak dikenal.", "")
		return
	}
	if err := s.store.SetSiteEnabled(c.Request.Context(), site.ID, user.ID, enabled); err != nil {
		log.Printf("%s situs %s/%s: %v", action, user.Username, site.Label, err)
		s.renderSiteDetail(c, user, sess, http.StatusInternalServerError, site, "Gagal mengubah status situs: "+err.Error(), "")
		return
	}
	if action == "stop" {
		s.cancelSiteJob(site.ID)
	}
	status := map[string]string{"stop": "stopped", "restart": "restarted"}[action]
	c.Redirect(http.StatusSeeOther, "/sites/detail?id="+strconv.FormatInt(site.ID, 10)+"&control="+status)
}

func (s *Server) cancelSiteJob(siteID int64) {
	s.siteJobsMu.Lock()
	defer s.siteJobsMu.Unlock()
	job := s.siteJobs[siteID]
	if job == nil {
		return
	}
	if job.Running && job.Cancel != nil {
		job.Cancel()
	}
	if job.Running {
		job.Running = false
		job.Done = true
		job.Error = "dibatalkan"
		job.Message = "Proses dihentikan."
		job.FinishedAt = s.now()
	}
	delete(s.siteJobs, siteID)
}

func (s *Server) handleSiteLogClose(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		c.String(http.StatusBadRequest, "ID situs tidak valid.")
		return
	}
	site, ok := s.siteForRequest(c, user, id)
	if !ok {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("kind")))
	if kind != "php" && kind != "queue" && kind != "scheduler" {
		s.renderSiteDetail(c, user, sess, http.StatusBadRequest, site, "Jenis log tidak valid.", "")
		return
	}
	mark := siteLogMark{Since: s.now()}
	if kind == "php" {
		if fi, err := s.files.Stat(user.Username, ".php-logs/fpm.log"); err == nil {
			mark.FPMOffset = fi.Size()
		}
		if site.Framework == "laravel" {
			if fi, err := s.files.Stat(user.Username, "sites/"+site.Label+"/storage/logs/laravel.log"); err == nil {
				mark.LaravelOffset = fi.Size()
			}
		}
	}
	s.setSiteLogMark(user.ID, site.ID, kind, mark)
	c.Redirect(http.StatusSeeOther, "/sites/detail?id="+strconv.FormatInt(site.ID, 10)+"&log_closed=1")
}

func (s *Server) readLaravelLog(user store.User, site store.Site, maxLines int, offset int64) (string, error) {
	f, err := s.files.OpenRead(user.Username, "sites/"+site.Label+"/storage/logs/laravel.log")
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := offset
	if start < 0 || start > info.Size() {
		start = 0
	}
	const maxBytes int64 = 64 << 10
	if info.Size()-start > maxBytes {
		start = info.Size() - maxBytes
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return "", err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return "", err
	}
	text := strings.TrimRight(string(data), "\n")
	if text == "" {
		return "", nil
	}
	lines := strings.Split(text, "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n"), nil
}

func (s *Server) handleSiteJobStatus(c *gin.Context, user store.User, _ store.Session) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Query("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID situs tidak valid."})
		return
	}
	if _, err := s.store.SiteByIDForUser(c.Request.Context(), id, user.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.String(http.StatusNotFound, "not found")
			return
		}
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	view := s.siteJobSnapshot(id)
	if view == nil {
		view = &appDepsView{Done: false, Running: false, Message: "Belum ada proses."}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, view)
}
