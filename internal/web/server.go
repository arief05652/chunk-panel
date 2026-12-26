package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/config"
	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/secret"
	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/system"
	"github.com/arief05652/chunk-panel/internal/validate"
)

const (
	sessionCookieName = "chunk_panel_session"
	csrfCookieName    = "chunk_panel_csrf"
	sessionTTL        = 7 * 24 * time.Hour
	maxLoginAttempts  = 5
	loginWindow       = 5 * time.Minute

	defaultRAMMB         = 256
	defaultCPUPercent    = 50
	defaultDiskMB        = 1024
	defaultMaxDatabases  = 1
	defaultMaxSubdomains = 5
	defaultMaxTasks      = 512
	phpMyAdminHostPrefix = "db."
)

//go:embed templates/*.html static/*
var assets embed.FS

type HostingManager interface {
	ProvisionUser(ctx context.Context, username string) error
	ApplySlice(ctx context.Context, username string, ramMB, cpuPercent, maxTasks int) error
	ApplyDiskQuota(ctx context.Context, username string, diskMB int) error
	DatabaseUsage(ctx context.Context, username string) (int64, error)
	Usage(ctx context.Context, username string) (system.Usage, error)
	ApplyPHP(ctx context.Context, username string, ramMB int, version string) error
	DisablePHP(ctx context.Context, username string) error
	DisablePHPVersion(ctx context.Context, username, version string) error
	ApplyApp(ctx context.Context, username, label, workdir, command string, port int, runtime, runtimeVersion string) error
	RefreshApp(ctx context.Context, username, label, workdir, command string, port int, runtime, runtimeVersion string) error
	InstallAppDependencies(ctx context.Context, username, workdir, runtime, runtimeVersion string) (string, error)
	RuntimeVersions() system.RuntimeVersions
	RuntimeToolVersions(ctx context.Context) (uvVersion, nvmVersion string)
	InstallRuntime(ctx context.Context, runtime, version string) error
	UninstallRuntime(ctx context.Context, runtime, version string) error
	UpdateRuntimeTool(ctx context.Context, tool string) error
	StartApp(ctx context.Context, username, label string) error
	StopApp(ctx context.Context, username, label string) error
	RestartApp(ctx context.Context, username, label string) error
	DisableApp(ctx context.Context, username, label string) error
	AppStatus(ctx context.Context, username, label string) (string, error)
	AppLogs(ctx context.Context, username, label string, lines int) (string, error)
	EnsureDatabaseUser(ctx context.Context, username, password string) error
	SetDatabasePassword(ctx context.Context, username, password string) error
	CreateDatabase(ctx context.Context, username, label, password string) error
	DropDatabase(ctx context.Context, username, label string) error
	DropDatabaseUser(ctx context.Context, username string) error
	RemoveUser(ctx context.Context, username string) error
	FreezeUser(ctx context.Context, username string) error
	UnfreezeUser(ctx context.Context, username string) error
	DropAllUserDatabases(ctx context.Context, username string) error
}

type Server struct {
	cfg              config.Config
	store            *store.Store
	hosting          HostingManager
	files            *files.Manager
	templates        map[string]*template.Template
	engine           *gin.Engine
	devVersion       string
	version          string
	updateBin        string
	updateConfig     string
	checkLatest      func(context.Context) (releaseInfo, error)
	checkLatestURL   func(context.Context, string) (releaseInfo, error)
	startUpdate      func(bin, configPath, logPath string) error
	dnsConflict      func(ctx context.Context, domain, label string) (bool, error)
	phpSocket        func(username, version string) string
	loginLimiter     *loginLimiter
	dbKey            []byte
	now              func() time.Time
	phpMyAdminRoot   string
	phpMyAdminSocket string
	assetVersion     string
	disconnectSFTP   func(username string)
	runtimeMu        sync.Mutex
	runtimeJob       *runtimeJobState
	appDepsMu        sync.Mutex
	appDeps          map[int64]*appDepsJob
	siteJobsMu       sync.Mutex
	siteJobs         map[int64]*appDepsJob
	siteLogMu        sync.Mutex
	siteLogMarks     map[string]siteLogMark
}

type loginEntry struct {
	count   int
	resetAt time.Time
}

type loginLimiter struct {
	mu      sync.Mutex
	entries map[string]*loginEntry
	now     func() time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{entries: map[string]*loginEntry{}, now: time.Now}
}

func (l *loginLimiter) key(ip, username string) string {
	return ip + "|" + username
}

func (l *loginLimiter) allow(ip, username string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := l.key(ip, username)
	entry := l.entries[key]
	if entry == nil {
		return true
	}
	if !l.now().Before(entry.resetAt) {
		delete(l.entries, key)
		return true
	}
	return entry.count < maxLoginAttempts
}

func (l *loginLimiter) fail(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	key := l.key(ip, username)
	entry := l.entries[key]
	if entry == nil || !now.Before(entry.resetAt) {
		entry = &loginEntry{resetAt: now.Add(loginWindow)}
		l.entries[key] = entry
	}
	entry.count++
	if len(l.entries) > 4096 {
		for k, e := range l.entries {
			if !now.Before(e.resetAt) {
				delete(l.entries, k)
			}
		}
	}
}

func (l *loginLimiter) success(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, l.key(ip, username))
}

func requestIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// Header Cloudflare hanya dipercaya dari cloudflared lokal (loopback).
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" && net.ParseIP(cf) != nil {
			return cf
		}
	}
	return host
}

type pageData struct {
	Title              string
	User               *store.User
	CSRF               string
	Error              string
	Username           string
	Domain             string
	PanelHost          string
	SFTPAddr           string
	SFTPHost           string
	SFTPPort           string
	WhatsAppURL        string
	IsLanding          bool
	IsDocs             bool
	DevMode            bool
	Active             string
	Version            string
	AssetVersion       string
	Update             updateView
	Users              []adminUserView
	Summary            adminSummary
	Target             *store.User
	UsageView          usageView
	FormRAM            int
	FormCPU            int
	FormDisk           int
	FormMaxDB          int
	FormMaxSubdomains  int
	FormMaxTasks       int
	FormMaxBandwidth   int
	PHPVersions        []string
	NodeVersions       []string
	PythonVersions     []string
	FormPHPVersion     string
	FormRuntime        string
	FormRuntimeVersion string
	AdminSites         []adminSiteView
	TargetSites        []adminSiteView
	Sessions           []sessionView
	CurrentSession     *sessionView
	TargetSession      *sessionView
	Runtime            runtimeView
	FilesPath          string
	DiskBar            int
	Databases          []databaseView
	DBUsername         string
	DBPassword         string
	DBUsage            int
	DBMax              int
	DBBar              int
	PHPMYAdminURL      string
	TargetDBCount      int
	TargetSiteCount    int
	TargetBandwidth    bandwidthView
	SubdomainUsed      int
	SubdomainMax       int
	HasParent          bool
	ParentQuery        string
	Breadcrumbs        []breadcrumb
	Entries            []fileEntryView
	Usage              string
	Quota              string
	EditPath           string
	EditQuery          string
	EditContent        string
	BackQuery          string
	Notice             string
	Sites              []siteView
	Frameworks         []siteFrameworkOption
	FormLabel          string
	FormType           string
	FormFramework      string
	FormDocRoot        string
	SiteDetail         *siteDetailView
	Apps               []appView
	FormWorkdir        string
	FormCommand        string
	LogApp             *appView
	Logs               string
}

type usageView struct {
	Username      string `json:"username"`
	Available     bool   `json:"available"`
	Status        string `json:"status"`
	CPUDisplay    string `json:"cpu_display"`
	CPUBar        int    `json:"cpu_bar"`
	CPULimit      int    `json:"cpu_limit"`
	MemoryDisplay string `json:"memory_display"`
	MemoryBar     int    `json:"memory_bar"`
	MemoryLimit   string `json:"memory_limit"`
	DiskDisplay   string `json:"disk_display"`
	DiskBar       int    `json:"disk_bar"`
	DiskLimit     string `json:"disk_limit"`
	TasksDisplay  string `json:"tasks_display"`
	TasksBar      int    `json:"tasks_bar"`
	TasksLimit    int    `json:"tasks_limit"`
	Error         string `json:"error,omitempty"`
}

type adminUserView struct {
	store.User
	Usage         usageView
	DatabaseCount int
	SiteCount     int
	Bandwidth     bandwidthView
	Session       *sessionView
}

type adminSummary struct {
	Total        int    `json:"total"`
	Active       int    `json:"active"`
	Disabled     int    `json:"disabled"`
	RAMAlloc     string `json:"ram_alloc"`
	CPUAlloc     string `json:"cpu_alloc"`
	DiskAlloc    string `json:"disk_alloc"`
	RAMUsed      string `json:"ram_used"`
	CPUUsed      string `json:"cpu_used"`
	DiskUsed     string `json:"disk_used"`
	RAMPercent   string `json:"ram_percent"`
	CPUPercent   string `json:"cpu_percent"`
	DiskPercent  string `json:"disk_percent"`
	DBPercent    string `json:"db_percent"`
	RAMBar       int    `json:"ram_bar"`
	CPUBar       int    `json:"cpu_bar"`
	DiskBar      int    `json:"disk_bar"`
	DBBar        int    `json:"db_bar"`
	DatabaseUsed int    `json:"database_used"`
	DatabaseMax  int    `json:"database_max"`
	TotalSites   int    `json:"total_sites"`
	PHPSites     int    `json:"php_sites"`
	AppSites     int    `json:"app_sites"`
}

type usageRaw struct {
	DiskKnown   bool
	DiskBytes   int64
	MemoryKnown bool
	MemoryBytes int64
	CPUKnown    bool
	CPUPercent  float64
}

func New(cfg config.Config, st *store.Store, hosting HostingManager) (*Server, error) {
	return NewWithFiles(cfg, st, hosting, files.NewManager(cfg.HostingRoot, nil))
}

func NewWithFiles(cfg config.Config, st *store.Store, hosting HostingManager, fm *files.Manager) (*Server, error) {
	if hosting == nil {
		return nil, errors.New("hosting manager wajib diisi")
	}
	if fm == nil {
		return nil, errors.New("file manager wajib diisi")
	}
	fm.SetExtraUsage(func(username string) (int64, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		size, err := hosting.DatabaseUsage(ctx, username)
		if err != nil {
			log.Printf("hitung pemakaian database %s: %v", username, err)
			return 0, nil
		}
		return size, nil
	})
	templates, err := parseTemplates()
	if err != nil {
		return nil, err
	}
	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, fmt.Errorf("static fs: %w", err)
	}
	dbKey, err := secret.LoadOrCreateKey(cfg.DBKeyPath)
	if err != nil {
		return nil, fmt.Errorf("muat key database: %w", err)
	}
	assetVersion, err := staticAssetVersion(staticFS)
	if err != nil {
		return nil, fmt.Errorf("hash static asset: %w", err)
	}

	s := &Server{
		cfg:              cfg,
		store:            st,
		hosting:          hosting,
		files:            fm,
		templates:        templates,
		version:          "dev",
		updateBin:        defaultUpdateBin,
		updateConfig:     defaultUpdateConfig,
		checkLatest:      fetchLatestRelease,
		checkLatestURL:   fetchLatestReleaseURL,
		startUpdate:      startUpdateScript,
		dnsConflict:      defaultDNSConflict,
		phpSocket:        func(username, version string) string { return system.PHPSocketPath(username, version) },
		loginLimiter:     newLoginLimiter(),
		dbKey:            dbKey,
		now:              time.Now,
		phpMyAdminRoot:   cfg.PHPMYAdminRoot,
		phpMyAdminSocket: cfg.PHPMYAdminSocket,
		assetVersion:     assetVersion,
	}
	if cfg.DevMode {
		s.devVersion = strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	engine := gin.New()
	engine.Use(gin.Recovery())
	engine.Use(securityHeaders)

	engine.StaticFS("/static", http.FS(staticFS))
	engine.GET("/healthz", s.handleHealth)
	if cfg.DevMode {
		engine.GET("/__dev/version", s.handleDevVersion)
		engine.GET("/__dev/reload.js", s.handleDevReloadJS)
	}
	engine.GET("/", s.handleLanding)
	engine.GET("/docs", s.handleDocs)
	engine.GET("/login", s.handleLoginGet)
	engine.POST("/login", s.handleLoginPost)
	engine.POST("/logout", s.withAuth(s.handleLogout))
	engine.GET("/dashboard", s.withAuth(s.handleDashboard))
	engine.GET("/account", s.withUser(s.handleAccount))
	engine.GET("/api/usage", s.handleAPIUsage)
	engine.GET("/api/subdomain/check", s.withUser(s.handleSubdomainCheck))
	engine.GET("/sites", s.withUser(s.handleSites))
	engine.POST("/sites", s.withUser(s.handleSiteCreate))
	engine.POST("/sites/delete", s.withUser(s.handleSiteDelete))
	engine.POST("/sites/rename", s.withUser(s.handleSiteRename))
	engine.GET("/sites/detail", s.withUser(s.handleSiteDetail))
	engine.POST("/sites/action", s.withUser(s.handleSiteAction))
	engine.POST("/sites/services", s.withUser(s.handleSiteServices))
	engine.POST("/sites/control", s.withUser(s.handleSiteControl))
	engine.POST("/sites/log/close", s.withUser(s.handleSiteLogClose))
	engine.GET("/sites/jobs/status", s.withUser(s.handleSiteJobStatus))
	engine.GET("/apps", s.withUser(s.handleApps))
	engine.POST("/apps", s.withUser(s.handleAppCreate))
	engine.POST("/apps/start", s.withUser(s.handleAppStart))
	engine.POST("/apps/stop", s.withUser(s.handleAppStop))
	engine.POST("/apps/restart", s.withUser(s.handleAppRestart))
	engine.POST("/apps/delete", s.withUser(s.handleAppDelete))
	engine.POST("/apps/rename", s.withUser(s.handleAppRename))
	engine.GET("/apps/logs", s.withUser(s.handleAppLogs))
	engine.POST("/apps/install-deps", s.withUser(s.handleAppInstallDeps))
	engine.GET("/apps/install-deps/status", s.withUser(s.handleAppDepsStatus))
	engine.GET("/files", s.withUser(s.handleFiles))
	engine.GET("/api/files/tree", s.withUser(s.handleFilesTree))
	engine.POST("/files/mkdir", s.withUser(s.handleFilesMkdir))
	engine.POST("/files/create", s.withUser(s.handleFilesCreate))
	engine.POST("/files/upload", s.withUser(s.handleFilesUpload))
	engine.GET("/files/download", s.withUser(s.handleFilesDownload))
	engine.GET("/files/edit", s.withUser(s.handleFileEditGet))
	engine.POST("/files/edit", s.withUser(s.handleFileEditPost))
	engine.POST("/files/rename", s.withUser(s.handleFilesRename))
	engine.POST("/files/delete", s.withUser(s.handleFilesDelete))
	engine.POST("/files/extract", s.withUser(s.handleFilesExtract))
	engine.GET("/databases", s.withUser(s.handleDatabases))
	engine.POST("/databases", s.withUser(s.handleDatabaseCreate))
	engine.POST("/databases/delete", s.withUser(s.handleDatabaseDelete))
	engine.POST("/databases/password", s.withUser(s.handleDatabasePassword))
	engine.POST("/databases/phpmyadmin", s.withUser(s.handleDatabasePHPMYAdmin))

	engine.GET("/api/admin/usage", s.handleAdminAPIUsage)
	engine.GET("/admin", s.withAdmin(s.handleAdminHome))
	engine.GET("/admin/users", s.withAdmin(s.handleAdminUsers))
	engine.GET("/admin/sites", s.withAdmin(s.handleAdminSites))
	engine.GET("/admin/sessions", s.withAdmin(s.handleAdminSessions))
	engine.POST("/admin/sessions/logout", s.withAdmin(s.handleAdminSessionLogout))
	engine.GET("/admin/runtimes", s.withAdmin(s.handleAdminRuntimes))
	engine.POST("/admin/runtimes/install", s.withAdmin(s.handleAdminRuntimeInstall))
	engine.POST("/admin/runtimes/uninstall", s.withAdmin(s.handleAdminRuntimeUninstall))
	engine.POST("/admin/runtimes/update", s.withAdmin(s.handleAdminRuntimeUpdate))
	engine.GET("/admin/runtimes/status", s.withAdmin(s.handleAdminRuntimeStatus))
	engine.POST("/admin/users", s.withAdmin(s.handleAdminUserCreate))
	engine.GET("/admin/users/:username", s.withAdmin(s.handleAdminUserDetail))
	engine.POST("/admin/users/:username/limits", s.withAdmin(s.handleAdminUserLimits))
	engine.POST("/admin/users/:username/password", s.withAdmin(s.handleAdminUserPassword))
	engine.POST("/admin/users/:username/status", s.withAdmin(s.handleAdminUserStatus))
	engine.POST("/admin/users/:username/delete", s.withAdmin(s.handleAdminUserDelete))
	engine.POST("/admin/users/:username/sites/rename", s.withAdmin(s.handleAdminSiteRename))
	engine.GET("/admin/update", s.withAdmin(s.handleAdminUpdateGet))
	engine.GET("/admin/update/status", s.withAdmin(s.handleAdminUpdateStatus))
	engine.POST("/admin/update", s.withAdmin(s.handleAdminUpdatePost))

	s.engine = engine
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.routeHost)
}

func parseTemplates() (map[string]*template.Template, error) {
	pages := map[string][]string{
		"landing":         {"templates/layout.html", "templates/landing.html"},
		"docs":            {"templates/layout.html", "templates/docs.html"},
		"login":           {"templates/layout.html", "templates/login.html"},
		"dashboard":       {"templates/layout.html", "templates/dashboard.html"},
		"account":         {"templates/layout.html", "templates/account.html"},
		"sites":           {"templates/layout.html", "templates/sites.html"},
		"site_detail":     {"templates/layout.html", "templates/site_detail.html"},
		"apps":            {"templates/layout.html", "templates/apps.html"},
		"app_logs":        {"templates/layout.html", "templates/app_logs.html"},
		"files":           {"templates/layout.html", "templates/files_tree.html", "templates/files.html"},
		"file_edit":       {"templates/layout.html", "templates/files_tree.html", "templates/file_edit.html"},
		"databases":       {"templates/layout.html", "templates/databases.html"},
		"admin_dashboard": {"templates/layout.html", "templates/admin_dashboard.html"},
		"admin_users":     {"templates/layout.html", "templates/admin_users.html"},
		"admin_user":      {"templates/layout.html", "templates/admin_user.html"},
		"admin_sites":     {"templates/layout.html", "templates/admin_sites.html"},
		"admin_sessions":  {"templates/layout.html", "templates/admin_sessions.html"},
		"admin_runtimes":  {"templates/layout.html", "templates/admin_runtimes.html"},
		"admin_update":    {"templates/layout.html", "templates/admin_update.html"},
	}
	out := make(map[string]*template.Template, len(pages))
	for name, files := range pages {
		t, err := template.New("layout").ParseFS(assets, files...)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		out[name] = t
	}
	return out, nil
}

func staticAssetVersion(staticFS fs.FS) (string, error) {
	h := sha256.New()
	for _, name := range []string{"style.css", "app.js", "editor.js", "theme.js", "logo.png"} {
		data, err := fs.ReadFile(staticFS, name)
		if err != nil {
			return "", err
		}
		_, _ = h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))[:12], nil
}

func securityHeaders(c *gin.Context) {
	if strings.HasPrefix(c.Request.URL.Path, "/static/") {
		c.Header("Cache-Control", "no-store")
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Referrer-Policy", "same-origin")
	c.Header("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'self'")
	if c.Request.TLS != nil || strings.EqualFold(c.Request.Header.Get("X-Forwarded-Proto"), "https") {
		c.Header("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
	c.Next()
}

func (s *Server) SetSFTPDisconnect(fn func(username string)) {
	s.disconnectSFTP = fn
}

func (s *Server) disconnectUserSFTP(username string) {
	if s.disconnectSFTP != nil {
		s.disconnectSFTP(username)
	}
}

func (s *Server) SetVersion(v string) {
	if v != "" {
		s.version = v
	}
}

func (s *Server) render(c *gin.Context, status int, page string, data pageData) {
	data.DevMode = s.cfg.DevMode
	data.Version = s.version
	data.AssetVersion = s.assetVersion
	t, ok := s.templates[page]
	if !ok {
		c.String(http.StatusInternalServerError, "template tidak ditemukan")
		return
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		log.Printf("render %s: %v", page, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Status(status)
	_, _ = c.Writer.Write(buf.Bytes())
}

const devReloadJS = `(() => {
  let current;
  const check = async () => {
    try {
      const res = await fetch("/__dev/version", { cache: "no-store" });
      if (!res.ok) return;
      const data = await res.json();
      if (!current) {
        current = data.version;
        return;
      }
      if (data.version !== current) location.reload();
    } catch {
      // Server sedang restart; coba lagi di interval berikutnya.
    }
  };
  check();
  setInterval(check, 500);
})();
`

func (s *Server) handleDevVersion(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"version": s.devVersion})
}

func (s *Server) handleDevReloadJS(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/javascript; charset=utf-8", []byte(devReloadJS))
}

func (s *Server) handleHealth(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "error"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (s *Server) handleLanding(c *gin.Context) {
	data := pageData{
		Title:       "Hosting Project",
		IsLanding:   true,
		WhatsAppURL: s.whatsappURL(),
	}
	if user, sess, ok := s.lookupSession(c.Request); ok {
		data.User = &user
		data.CSRF = sess.CSRF
	}
	s.render(c, http.StatusOK, "landing", data)
}

func (s *Server) handleDocs(c *gin.Context) {
	data := pageData{
		Title:  "Dokumentasi",
		IsDocs: true,
	}
	if user, sess, ok := s.lookupSession(c.Request); ok {
		data.User = &user
		data.CSRF = sess.CSRF
	}
	s.render(c, http.StatusOK, "docs", data)
}

func (s *Server) whatsappURL() string {
	message := "Halo, saya tertarik dengan layanan Chunk Panel."
	return "https://wa.me/" + s.cfg.WhatsAppNumber + "?text=" + url.QueryEscape(message)
}

func (s *Server) handleLoginGet(c *gin.Context) {
	if _, _, ok := s.lookupSession(c.Request); ok {
		c.Redirect(http.StatusSeeOther, "/dashboard")
		return
	}
	s.renderLogin(c, http.StatusOK, "", "")
}

func (s *Server) handleLoginPost(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.Request.ParseForm(); err != nil {
		s.renderLogin(c, http.StatusBadRequest, "Form tidak valid.", "")
		return
	}
	cookie, err := c.Request.Cookie(csrfCookieName)
	if err != nil || !auth.Equal(cookie.Value, c.Request.PostFormValue("csrf_token")) {
		s.renderLogin(c, http.StatusForbidden, "Sesi form kedaluwarsa. Coba lagi.", "")
		return
	}

	username := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("username")))
	password := c.Request.PostFormValue("password")
	if username == "" || password == "" {
		s.renderLogin(c, http.StatusBadRequest, "Username dan password wajib diisi.", username)
		return
	}
	ip := requestIP(c.Request)
	if !s.loginLimiter.allow(ip, username) {
		c.Header("Retry-After", "300")
		s.renderLogin(c, http.StatusTooManyRequests, "Terlalu banyak percobaan login. Coba lagi nanti.", username)
		return
	}

	user, err := s.store.UserByUsername(c.Request.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		auth.DummyCheckPassword(password)
		s.loginLimiter.fail(ip, username)
		s.renderLogin(c, http.StatusUnauthorized, "Username atau password salah.", username)
		return
	}
	if err != nil {
		log.Printf("login lookup: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	passwordOK := auth.CheckPassword(user.PasswordHash, password)
	if !passwordOK || user.Disabled {
		s.loginLimiter.fail(ip, username)
		s.renderLogin(c, http.StatusUnauthorized, "Username atau password salah.", username)
		return
	}
	now := s.now()
	// User biasa boleh login di beberapa perangkat; admin tetap satu sesi.
	if user.Role == "admin" {
		if _, err := s.store.DeleteSessionByUserID(c.Request.Context(), user.ID); err != nil {
			log.Printf("hapus sesi admin lama %s: %v", username, err)
			c.String(http.StatusInternalServerError, "internal error")
			return
		}
	}
	s.loginLimiter.success(ip, username)

	token, err := auth.NewToken()
	if err != nil {
		log.Printf("buat token session: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	csrf, err := auth.NewToken()
	if err != nil {
		log.Printf("buat token csrf: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	expires := now.Add(sessionTTL)
	userAgent := c.Request.UserAgent()
	if len(userAgent) > 255 {
		userAgent = userAgent[:255]
	}
	if err := s.store.CreateSession(c.Request.Context(), auth.HashToken(token), user.ID, csrf, expires, ip, userAgent); err != nil {
		log.Printf("simpan session: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	s.setSessionCookie(c, token, sessionTTL)
	c.Redirect(http.StatusSeeOther, "/dashboard")
}

func (s *Server) renderLogin(c *gin.Context, status int, errMsg, username string) {
	csrf, err := s.ensureCSRFCookie(c)
	if err != nil {
		log.Printf("buat csrf login: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	s.render(c, status, "login", pageData{
		Title:       "Masuk",
		CSRF:        csrf,
		Error:       errMsg,
		Username:    username,
		WhatsAppURL: s.whatsappURL(),
	})
}

func (s *Server) ensureCSRFCookie(c *gin.Context) (string, error) {
	if cookie, err := c.Request.Cookie(csrfCookieName); err == nil && cookie.Value != "" {
		return cookie.Value, nil
	}
	token, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     csrfCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(c.Request),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   3600,
	})
	return token, nil
}

type authedHandler func(*gin.Context, store.User, store.Session)

func (s *Server) withAuth(next authedHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, sess, ok := s.lookupSession(c.Request)
		if !ok {
			s.clearSessionCookie(c)
			c.Redirect(http.StatusSeeOther, "/login")
			c.Abort()
			return
		}
		next(c, user, sess)
	}
}

func (s *Server) withUser(next authedHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, sess, ok := s.lookupSession(c.Request)
		if !ok {
			s.clearSessionCookie(c)
			c.Redirect(http.StatusSeeOther, "/login")
			c.Abort()
			return
		}
		if user.Role != "user" {
			c.String(http.StatusForbidden, "forbidden")
			c.Abort()
			return
		}
		next(c, user, sess)
	}
}

func (s *Server) withAdmin(next authedHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, sess, ok := s.lookupSession(c.Request)
		if !ok {
			s.clearSessionCookie(c)
			c.Redirect(http.StatusSeeOther, "/login")
			c.Abort()
			return
		}
		if user.Role != "admin" {
			c.String(http.StatusForbidden, "forbidden")
			c.Abort()
			return
		}
		next(c, user, sess)
	}
}

func (s *Server) lookupSession(r *http.Request) (store.User, store.Session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return store.User{}, store.Session{}, false
	}
	tokenHash := auth.HashToken(cookie.Value)
	now := s.now()
	user, sess, err := s.store.SessionUser(r.Context(), tokenHash, now)
	if err != nil {
		return store.User{}, store.Session{}, false
	}
	if user.Disabled {
		_ = s.store.DeleteSession(r.Context(), tokenHash)
		return store.User{}, store.Session{}, false
	}
	if sess.LastSeen.IsZero() || now.Sub(sess.LastSeen) >= 30*time.Second {
		if err := s.store.TouchSession(r.Context(), tokenHash, now); err != nil {
			log.Printf("update last_seen session: %v", err)
		}
		sess.LastSeen = now
	}
	return user, sess, true
}

func (s *Server) parsePostForm(c *gin.Context) bool {
	return s.parsePostFormLimit(c, 1<<20)
}

func (s *Server) parsePostFormLimit(c *gin.Context, limit int64) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	if err := c.Request.ParseForm(); err != nil {
		c.String(http.StatusBadRequest, "Form tidak valid")
		return false
	}
	return true
}

func (s *Server) checkSessionCSRF(c *gin.Context, sess store.Session) bool {
	if !auth.Equal(sess.CSRF, c.Request.PostFormValue("csrf_token")) {
		c.String(http.StatusForbidden, "CSRF token tidak valid")
		return false
	}
	return true
}

func (s *Server) handleLogout(c *gin.Context, _ store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	if err := s.store.DeleteSession(c.Request.Context(), sess.TokenHash); err != nil {
		log.Printf("hapus session: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	s.clearSessionCookie(c)
	c.Redirect(http.StatusSeeOther, "/login")
}

func (s *Server) handleDashboard(c *gin.Context, user store.User, sess store.Session) {
	if user.Role == "admin" {
		c.Redirect(http.StatusSeeOther, "/admin/users")
		return
	}
	s.render(c, http.StatusOK, "dashboard", pageData{
		Title:     "Dashboard",
		User:      &user,
		CSRF:      sess.CSRF,
		Active:    "dashboard",
		Domain:    s.cfg.Domain,
		PanelHost: s.cfg.PanelHost,
		SFTPAddr:  s.cfg.SFTPAddr,
		UsageView: s.buildUsageView(c.Request.Context(), user),
	})
}

func (s *Server) handleAPIUsage(c *gin.Context) {
	user, _, ok := s.lookupSession(c.Request)
	if !ok {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if user.Role != "user" {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, s.buildUsageView(c.Request.Context(), user))
}

func (s *Server) handleAccount(c *gin.Context, user store.User, sess store.Session) {
	host, port := s.sftpHostPort()
	s.render(c, http.StatusOK, "account", pageData{
		Title:          "Akun",
		User:           &user,
		CSRF:           sess.CSRF,
		Active:         "account",
		SFTPHost:       host,
		SFTPPort:       port,
		Quota:          formatBytes(int64(user.DiskMB) << 20),
		CurrentSession: sessionViewFromCurrent(user, sess),
	})
}

func (s *Server) sftpHostPort() (string, string) {
	host := "sftp." + s.cfg.Domain
	_, port, err := net.SplitHostPort(s.cfg.SFTPAddr)
	if err != nil || port == "" {
		return host, s.cfg.SFTPAddr
	}
	return host, port
}

func (s *Server) handleAdminHome(c *gin.Context, current store.User, sess store.Session) {
	_, summary, err := s.collectAdminData(c.Request.Context())
	if err != nil {
		log.Printf("dashboard admin: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	s.render(c, http.StatusOK, "admin_dashboard", pageData{
		Title:   "Dashboard Admin",
		User:    &current,
		CSRF:    sess.CSRF,
		Active:  "admin_dashboard",
		Summary: summary,
	})
}

func (s *Server) handleAdminAPIUsage(c *gin.Context) {
	user, _, ok := s.lookupSession(c.Request)
	if !ok {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if user.Role != "admin" {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return
	}
	_, summary, err := s.collectAdminData(c.Request.Context())
	if err != nil {
		log.Printf("api usage admin: %v", err)
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "gagal membaca monitoring"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, summary)
}

func (s *Server) handleAdminUsers(c *gin.Context, current store.User, sess store.Session) {
	s.renderAdminUsers(c, current, sess, http.StatusOK, "", "", defaultRAMMB, defaultCPUPercent, defaultDiskMB, defaultMaxDatabases, defaultMaxSubdomains, defaultMaxTasks, 0)
}

func (s *Server) renderAdminUsers(c *gin.Context, current store.User, sess store.Session, status int, errMsg, formUsername string, formRAM, formCPU, formDisk, formMaxDB, formMaxSub, formMaxTasks, formMaxBandwidth int) {
	views, summary, err := s.collectAdminData(c.Request.Context())
	if err != nil {
		log.Printf("list users: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	notice := ""
	if c.Query("deleted") == "1" {
		notice = "User berhasil dihapus."
	}
	s.render(c, status, "admin_users", pageData{
		Title:             "Kelola User",
		User:              &current,
		CSRF:              sess.CSRF,
		Active:            "admin_users",
		Notice:            notice,
		Error:             errMsg,
		Username:          formUsername,
		FormRAM:           formRAM,
		FormCPU:           formCPU,
		FormDisk:          formDisk,
		FormMaxDB:         formMaxDB,
		FormMaxSubdomains: formMaxSub,
		FormMaxTasks:      formMaxTasks,
		FormMaxBandwidth:  formMaxBandwidth,
		Users:             views,
		Summary:           summary,
	})
}

func summarizeUsers(users []store.User) adminSummary {
	summary := adminSummary{Total: len(users)}
	var ramMB, cpuPercent, diskMB int
	for _, u := range users {
		if u.Disabled {
			summary.Disabled++
		} else {
			summary.Active++
		}
		ramMB += u.RAMMB
		cpuPercent += u.CPUPercent
		diskMB += u.DiskMB
	}
	summary.RAMAlloc = formatBytes(int64(ramMB) << 20)
	summary.CPUAlloc = fmt.Sprintf("%d%%", cpuPercent)
	summary.DiskAlloc = formatBytes(int64(diskMB) << 20)
	return summary
}

func (s *Server) collectAdminData(ctx context.Context) ([]adminUserView, adminSummary, error) {
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil, adminSummary{}, err
	}
	summary := summarizeUsers(users)
	activeSessions, err := s.store.ListActiveSessions(ctx, s.now())
	if err != nil {
		return nil, adminSummary{}, err
	}
	sessionByUser := map[int64]*sessionView{}
	for _, item := range activeSessions {
		if _, ok := sessionByUser[item.UserID]; ok {
			continue
		}
		view := sessionViewFromActive(item, "")
		sessionByUser[item.UserID] = &view
	}
	bandwidthByUser, err := s.store.ListBandwidthUsage(ctx)
	if err != nil {
		return nil, adminSummary{}, err
	}
	sites, err := s.store.ListAllSites(ctx)
	if err != nil {
		return nil, adminSummary{}, err
	}
	summary.TotalSites = len(sites)
	siteCountByUser := map[int64]int{}
	for _, site := range sites {
		siteCountByUser[site.UserID]++
		switch site.Type {
		case "php":
			summary.PHPSites++
		case "app":
			summary.AppSites++
		}
	}
	views := make([]adminUserView, 0, len(users))
	var ramUsed, diskUsed int64
	var ramLimit, diskLimit int64
	var cpuUsed float64
	var cpuLimit int64
	for _, u := range users {
		dbCount, err := s.store.CountDatabasesByUser(ctx, u.ID)
		if err != nil {
			log.Printf("hitung database %s: %v", u.Username, err)
			dbCount = 0
		}
		view, raw := s.buildUsageViewRaw(ctx, u)
		views = append(views, adminUserView{User: u, Usage: view, DatabaseCount: dbCount, SiteCount: siteCountByUser[u.ID], Bandwidth: bandwidthViewFor(u, bandwidthByUser[u.ID]), Session: sessionByUser[u.ID]})
		summary.DatabaseUsed += dbCount
		summary.DatabaseMax += u.MaxDatabases
		ramLimit += int64(u.RAMMB) << 20
		diskLimit += int64(u.DiskMB) << 20
		cpuLimit += int64(u.CPUPercent)
		if raw.MemoryKnown {
			ramUsed += raw.MemoryBytes
		}
		if raw.DiskKnown {
			diskUsed += raw.DiskBytes
		}
		if raw.CPUKnown {
			cpuUsed += raw.CPUPercent
		}
	}
	summary.RAMUsed = formatBytes(ramUsed)
	summary.DiskUsed = formatBytes(diskUsed)
	summary.CPUUsed = fmt.Sprintf("%.1f%%", cpuUsed)
	summary.RAMBar = usageBar(ramUsed, ramLimit)
	summary.DiskBar = usageBar(diskUsed, diskLimit)
	summary.CPUBar = usageBar(int64(math.Round(cpuUsed*100)), cpuLimit*100)
	summary.DBBar = usageBar(int64(summary.DatabaseUsed), int64(summary.DatabaseMax))
	summary.RAMPercent = strconv.Itoa(summary.RAMBar) + "%"
	summary.CPUPercent = strconv.Itoa(summary.CPUBar) + "%"
	summary.DiskPercent = strconv.Itoa(summary.DiskBar) + "%"
	summary.DBPercent = strconv.Itoa(summary.DBBar) + "%"
	return views, summary, nil
}

func usageBar(used, limit int64) int {
	if limit <= 0 || used <= 0 {
		return 0
	}
	p := int(math.Round(float64(used) / float64(limit) * 100))
	if p > 100 {
		return 100
	}
	return p
}

func (s *Server) buildUsageView(ctx context.Context, u store.User) usageView {
	view, _ := s.buildUsageViewRaw(ctx, u)
	return view
}

func (s *Server) buildUsageViewRaw(ctx context.Context, u store.User) (usageView, usageRaw) {
	var raw usageRaw
	view := usageView{
		Username:      u.Username,
		Status:        "Tidak tersedia",
		CPUDisplay:    "—",
		CPULimit:      u.CPUPercent,
		MemoryDisplay: "—",
		MemoryLimit:   formatBytes(int64(u.RAMMB) << 20),
		DiskDisplay:   "—",
		DiskLimit:     formatBytes(int64(u.DiskMB) << 20),
		TasksDisplay:  "—",
		TasksLimit:    u.MaxTasks,
	}
	diskUsed, err := s.files.Usage(u.Username)
	if err != nil {
		log.Printf("usage disk %s: %v", u.Username, err)
		view.Error = "Gagal membaca pemakaian disk."
	} else {
		raw.DiskKnown = true
		raw.DiskBytes = diskUsed
		view.DiskDisplay = formatBytes(diskUsed)
		view.DiskBar = usageBar(diskUsed, int64(u.DiskMB)<<20)
	}

	usage, err := s.hosting.Usage(ctx, u.Username)
	if err != nil {
		log.Printf("usage systemd %s: %v", u.Username, err)
		view.Status = "Monitoring tidak tersedia"
		if view.Error == "" {
			view.Error = "Monitoring systemd tidak tersedia."
		}
		return view, raw
	}
	if !usage.Available {
		view.Status = "Slice belum tersedia"
		return view, raw
	}
	view.Available = true
	view.Status = "Slice aktif"
	if usage.ActiveState != "" && usage.ActiveState != "active" {
		view.Status = "Slice " + usage.ActiveState
	}
	if usage.CPUKnown {
		raw.CPUKnown = true
		raw.CPUPercent = usage.CPUPercent
		view.CPUDisplay = fmt.Sprintf("%.1f%%", usage.CPUPercent)
		view.CPUBar = usageBar(int64(math.Round(usage.CPUPercent*100)), int64(u.CPUPercent)*100)
	}
	if usage.MemoryKnown {
		raw.MemoryKnown = true
		raw.MemoryBytes = usage.MemoryBytes
		view.MemoryDisplay = formatBytes(usage.MemoryBytes)
		view.MemoryBar = usageBar(usage.MemoryBytes, int64(u.RAMMB)<<20)
	}
	if usage.TasksKnown {
		view.TasksDisplay = strconv.Itoa(usage.Tasks)
		view.TasksBar = usageBar(int64(usage.Tasks), int64(u.MaxTasks))
	}
	return view, raw
}

func (s *Server) handleAdminUserCreate(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	username := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("username")))
	formRAM := formInt(c, "ram_mb", defaultRAMMB)
	formCPU := formInt(c, "cpu_percent", defaultCPUPercent)
	formDisk := formInt(c, "disk_mb", defaultDiskMB)
	formMaxDB := formInt(c, "max_databases", defaultMaxDatabases)
	formMaxSub := formInt(c, "max_subdomains", defaultMaxSubdomains)
	formMaxTasks := formInt(c, "max_tasks", defaultMaxTasks)
	formMaxBandwidth := formInt(c, "bandwidth_limit_mb", 0)

	if err := validate.Username(username); err != nil {
		s.renderAdminUsers(c, current, sess, http.StatusBadRequest, err.Error(), username, formRAM, formCPU, formDisk, formMaxDB, formMaxSub, formMaxTasks, formMaxBandwidth)
		return
	}
	ramMB, cpuPercent, diskMB, maxDatabases, maxSubdomains, maxTasks, bandwidthLimitMB, err := parseLimits(c)
	if err != nil {
		s.renderAdminUsers(c, current, sess, http.StatusBadRequest, err.Error(), username, formRAM, formCPU, formDisk, formMaxDB, formMaxSub, formMaxTasks, formMaxBandwidth)
		return
	}
	hash, err := auth.HashPassword(c.Request.PostFormValue("password"))
	if err != nil {
		s.renderAdminUsers(c, current, sess, http.StatusBadRequest, err.Error(), username, formRAM, formCPU, formDisk, formMaxDB, formMaxSub, formMaxTasks, formMaxBandwidth)
		return
	}

	ctx := c.Request.Context()
	if _, err := s.store.CreateUser(ctx, username, hash, "user"); err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.renderAdminUsers(c, current, sess, http.StatusConflict, "Username sudah dipakai.", username, formRAM, formCPU, formDisk, formMaxDB, formMaxSub, formMaxTasks, formMaxBandwidth)
			return
		}
		log.Printf("buat user %s: %v", username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.store.UpdateLimits(ctx, username, ramMB, cpuPercent, diskMB, maxDatabases, maxSubdomains, maxTasks, bandwidthLimitMB); err != nil {
		_ = s.store.DeleteUser(ctx, username)
		log.Printf("set limit user %s: %v", username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}

	if err := s.hosting.ProvisionUser(ctx, username); err != nil {
		_ = s.store.DeleteUser(ctx, username)
		log.Printf("provision user %s: %v", username, err)
		s.renderAdminUsers(c, current, sess, http.StatusInternalServerError, "Gagal membuat OS user: "+err.Error(), username, formRAM, formCPU, formDisk, formMaxDB, formMaxSub, formMaxTasks, formMaxBandwidth)
		return
	}
	if err := s.hosting.ApplySlice(ctx, username, ramMB, cpuPercent, maxTasks); err != nil {
		_ = s.store.DeleteUser(ctx, username)
		log.Printf("apply slice %s: %v", username, err)
		s.renderAdminUsers(c, current, sess, http.StatusInternalServerError, "Gagal menerapkan limit: "+err.Error(), username, formRAM, formCPU, formDisk, formMaxDB, formMaxSub, formMaxTasks, formMaxBandwidth)
		return
	}
	if err := s.hosting.ApplyDiskQuota(ctx, username, diskMB); err != nil {
		_ = s.store.DeleteUser(ctx, username)
		log.Printf("apply quota %s: %v", username, err)
		s.renderAdminUsers(c, current, sess, http.StatusInternalServerError, "Gagal menerapkan kuota disk: "+err.Error(), username, formRAM, formCPU, formDisk, formMaxDB, formMaxSub, formMaxTasks, formMaxBandwidth)
		return
	}

	c.Redirect(http.StatusSeeOther, "/admin/users")
}

func (s *Server) handleAdminUserDetail(c *gin.Context, current store.User, sess store.Session) {
	target, ok := s.lookupTarget(c)
	if !ok {
		return
	}
	s.renderAdminUser(c, current, sess, target, http.StatusOK, "")
}

func (s *Server) handleAdminUserLimits(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	target, ok := s.lookupTarget(c)
	if !ok {
		return
	}
	ramMB, cpuPercent, diskMB, maxDatabases, maxSubdomains, maxTasks, bandwidthLimitMB, err := parseLimits(c)
	if err != nil {
		s.renderAdminUser(c, current, sess, target, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.hosting.ApplySlice(c.Request.Context(), target.Username, ramMB, cpuPercent, maxTasks); err != nil {
		log.Printf("apply slice %s: %v", target.Username, err)
		s.renderAdminUser(c, current, sess, target, http.StatusInternalServerError, "Gagal menerapkan limit: "+err.Error())
		return
	}
	if err := s.hosting.ApplyDiskQuota(c.Request.Context(), target.Username, diskMB); err != nil {
		log.Printf("apply quota %s: %v", target.Username, err)
		s.renderAdminUser(c, current, sess, target, http.StatusInternalServerError, "Gagal menerapkan kuota disk: "+err.Error())
		return
	}
	if err := s.store.UpdateLimits(c.Request.Context(), target.Username, ramMB, cpuPercent, diskMB, maxDatabases, maxSubdomains, maxTasks, bandwidthLimitMB); err != nil {
		log.Printf("update limits %s: %v", target.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	// Sesi SFTP menyimpan kuota saat login; putus agar kuota baru langsung berlaku.
	s.disconnectUserSFTP(target.Username)
	c.Redirect(http.StatusSeeOther, "/admin/users/"+target.Username)
}

func (s *Server) handleAdminUserPassword(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	target, ok := s.lookupTarget(c)
	if !ok {
		return
	}
	hash, err := auth.HashPassword(c.Request.PostFormValue("password"))
	if err != nil {
		s.renderAdminUser(c, current, sess, target, http.StatusBadRequest, err.Error())
		return
	}
	ctx := c.Request.Context()
	if err := s.store.UpdatePassword(ctx, target.Username, hash); err != nil {
		log.Printf("reset password %s: %v", target.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.store.DeleteSessionsForUser(ctx, target.ID); err != nil {
		log.Printf("hapus session user %s: %v", target.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if target.ID == current.ID {
		s.clearSessionCookie(c)
		c.Redirect(http.StatusSeeOther, "/login")
		return
	}
	c.Redirect(http.StatusSeeOther, "/admin/users/"+target.Username)
}

func (s *Server) handleAdminUserStatus(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	target, ok := s.lookupTarget(c)
	if !ok {
		return
	}
	disable := !target.Disabled
	if disable && target.ID == current.ID {
		s.renderAdminUser(c, current, sess, target, http.StatusBadRequest, "Tidak bisa menonaktifkan akun sendiri.")
		return
	}
	ctx := c.Request.Context()
	if disable {
		if err := s.store.SetDisabled(ctx, target.Username, true); err != nil {
			log.Printf("set disabled %s: %v", target.Username, err)
			c.String(http.StatusInternalServerError, "internal error")
			return
		}
		s.disconnectUserSFTP(target.Username)
		if err := s.store.DeleteSessionsForUser(ctx, target.ID); err != nil {
			log.Printf("hapus session user %s: %v", target.Username, err)
			c.String(http.StatusInternalServerError, "internal error")
			return
		}
		if err := s.hosting.FreezeUser(ctx, target.Username); err != nil {
			_ = s.store.SetDisabled(ctx, target.Username, false)
			log.Printf("freeze user %s: %v", target.Username, err)
			s.renderAdminUser(c, current, sess, target, http.StatusInternalServerError, "Gagal membekukan proses user: "+err.Error())
			return
		}
	} else {
		if err := s.store.SetDisabled(ctx, target.Username, false); err != nil {
			log.Printf("aktifkan %s: %v", target.Username, err)
			c.String(http.StatusInternalServerError, "internal error")
			return
		}
		if err := s.hosting.UnfreezeUser(ctx, target.Username); err != nil {
			_ = s.store.SetDisabled(ctx, target.Username, true)
			log.Printf("unfreeze user %s: %v", target.Username, err)
			s.renderAdminUser(c, current, sess, target, http.StatusInternalServerError, "Gagal mencairkan proses user: "+err.Error())
			return
		}
	}
	c.Redirect(http.StatusSeeOther, "/admin/users/"+target.Username)
}

func (s *Server) handleAdminUserDelete(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	target, ok := s.lookupTarget(c)
	if !ok {
		return
	}
	if target.ID == current.ID {
		s.renderAdminUser(c, current, sess, target, http.StatusBadRequest, "Tidak bisa menghapus akun sendiri.")
		return
	}
	ctx := c.Request.Context()
	s.disconnectUserSFTP(target.Username)
	_ = s.hosting.UnfreezeUser(ctx, target.Username)
	var cleanupErrors []string
	addErr := func(step string, err error) {
		if err == nil {
			return
		}
		log.Printf("%s %s: %v", step, target.Username, err)
		cleanupErrors = append(cleanupErrors, step+": "+err.Error())
	}
	apps, err := s.store.ListAppsByUser(ctx, target.ID)
	if err != nil {
		log.Printf("list app %s: %v", target.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	for _, app := range apps {
		addErr("stop app "+app.Label, s.hosting.DisableApp(ctx, target.Username, app.Label))
	}
	addErr("hapus database", s.hosting.DropAllUserDatabases(ctx, target.Username))
	addErr("hapus akun database", s.hosting.DropDatabaseUser(ctx, target.Username))
	addErr("hapus PHP", s.hosting.DisablePHP(ctx, target.Username))
	addErr("hapus user sistem", s.hosting.RemoveUser(ctx, target.Username))
	if len(cleanupErrors) > 0 {
		s.renderAdminUser(c, current, sess, target, http.StatusInternalServerError, "Gagal menghapus tuntas: "+strings.Join(cleanupErrors, "; ")+". Perbaiki error lalu ulangi hapus.")
		return
	}
	if err := s.store.DeleteUser(ctx, target.Username); err != nil {
		log.Printf("hapus record user %s: %v", target.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	c.Redirect(http.StatusSeeOther, "/admin/users?deleted=1")
}

func (s *Server) lookupTarget(c *gin.Context) (store.User, bool) {
	username := c.Param("username")
	target, err := s.store.UserByUsername(c.Request.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return store.User{}, false
	}
	if err != nil {
		log.Printf("lookup target %s: %v", username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return store.User{}, false
	}
	return target, true
}

func (s *Server) renderAdminUser(c *gin.Context, current store.User, sess store.Session, target store.User, status int, errMsg string) {
	dbCount, err := s.store.CountDatabasesByUser(c.Request.Context(), target.ID)
	if err != nil {
		log.Printf("hitung database %s: %v", target.Username, err)
		dbCount = 0
	}
	sites, err := s.store.ListSitesByUser(c.Request.Context(), target.ID)
	if err != nil {
		log.Printf("list situs %s: %v", target.Username, err)
	}
	var targetSession *sessionView
	if active, sessionErr := s.store.ActiveSessionByUser(c.Request.Context(), target.ID, s.now()); sessionErr == nil {
		view := sessionViewFromActive(active, sess.TokenHash)
		targetSession = &view
	} else if !errors.Is(sessionErr, store.ErrNotFound) {
		log.Printf("cek sesi %s: %v", target.Username, sessionErr)
	}
	bandwidthUsage, bwErr := s.store.ListBandwidthUsage(c.Request.Context())
	if bwErr != nil {
		log.Printf("bandwidth %s: %v", target.Username, bwErr)
	}
	s.render(c, status, "admin_user", pageData{
		Title:           "User " + target.Username,
		User:            &current,
		CSRF:            sess.CSRF,
		Active:          "admin_users",
		Error:           errMsg,
		Target:          &target,
		UsageView:       s.buildUsageView(c.Request.Context(), target),
		TargetDBCount:   dbCount,
		TargetSiteCount: len(sites),
		TargetSites:     s.adminSiteViews(c.Request.Context(), sites),
		TargetBandwidth: bandwidthViewFor(target, bandwidthUsage[target.ID]),
		TargetSession:   targetSession,
	})
}

func parseLimits(c *gin.Context) (int, int, int, int, int, int, int, error) {
	ramMB, err := strconv.Atoi(strings.TrimSpace(c.Request.PostFormValue("ram_mb")))
	if err != nil {
		return 0, 0, 0, 0, 0, 0, 0, errors.New("RAM harus berupa angka")
	}
	cpuPercent, err := strconv.Atoi(strings.TrimSpace(c.Request.PostFormValue("cpu_percent")))
	if err != nil {
		return 0, 0, 0, 0, 0, 0, 0, errors.New("CPU harus berupa angka")
	}
	diskMB, err := strconv.Atoi(strings.TrimSpace(c.Request.PostFormValue("disk_mb")))
	if err != nil {
		return 0, 0, 0, 0, 0, 0, 0, errors.New("Disk harus berupa angka")
	}
	maxDBRaw := strings.TrimSpace(c.Request.PostFormValue("max_databases"))
	maxDatabases := defaultMaxDatabases
	if maxDBRaw != "" {
		maxDatabases, err = strconv.Atoi(maxDBRaw)
		if err != nil {
			return 0, 0, 0, 0, 0, 0, 0, errors.New("Maks database harus berupa angka")
		}
	}
	maxSubRaw := strings.TrimSpace(c.Request.PostFormValue("max_subdomains"))
	maxSubdomains := defaultMaxSubdomains
	if maxSubRaw != "" {
		maxSubdomains, err = strconv.Atoi(maxSubRaw)
		if err != nil {
			return 0, 0, 0, 0, 0, 0, 0, errors.New("Maks subdomain harus berupa angka")
		}
	}
	maxTasksRaw := strings.TrimSpace(c.Request.PostFormValue("max_tasks"))
	maxTasks := defaultMaxTasks
	if maxTasksRaw != "" {
		maxTasks, err = strconv.Atoi(maxTasksRaw)
		if err != nil {
			return 0, 0, 0, 0, 0, 0, 0, errors.New("Maks tasks harus berupa angka")
		}
	}
	bandwidthRaw := strings.TrimSpace(c.Request.PostFormValue("bandwidth_limit_mb"))
	bandwidthLimitMB := 0
	if bandwidthRaw != "" {
		bandwidthLimitMB, err = strconv.Atoi(bandwidthRaw)
		if err != nil || bandwidthLimitMB < 0 || bandwidthLimitMB > maxBandwidthLimitMB {
			return 0, 0, 0, 0, 0, 0, 0, errors.New("Limit bandwidth harus angka 0-10485760 MB")
		}
	}
	if err := validate.Limits(ramMB, cpuPercent); err != nil {
		return 0, 0, 0, 0, 0, 0, 0, err
	}
	if err := validate.DiskMB(diskMB); err != nil {
		return 0, 0, 0, 0, 0, 0, 0, err
	}
	if err := validate.MaxDatabases(maxDatabases); err != nil {
		return 0, 0, 0, 0, 0, 0, 0, err
	}
	if err := validate.MaxSubdomains(maxSubdomains); err != nil {
		return 0, 0, 0, 0, 0, 0, 0, err
	}
	if err := validate.MaxTasks(maxTasks); err != nil {
		return 0, 0, 0, 0, 0, 0, 0, err
	}
	return ramMB, cpuPercent, diskMB, maxDatabases, maxSubdomains, maxTasks, bandwidthLimitMB, nil
}

func formInt(c *gin.Context, key string, fallback int) int {
	v, err := strconv.Atoi(strings.TrimSpace(c.Request.PostFormValue(key)))
	if err != nil {
		return fallback
	}
	return v
}

func (s *Server) setSessionCookie(c *gin.Context, token string, ttl time.Duration) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(c.Request),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
}

func (s *Server) clearSessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isHTTPS(c.Request),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (s *Server) isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
