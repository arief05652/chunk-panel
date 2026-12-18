package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/config"
	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/validate"
)

const (
	sessionCookieName = "chunk_panel_session"
	csrfCookieName    = "chunk_panel_csrf"
	sessionTTL        = 7 * 24 * time.Hour

	defaultRAMMB      = 256
	defaultCPUPercent = 50
)

//go:embed templates/*.html static/*
var assets embed.FS

type HostingManager interface {
	ProvisionUser(ctx context.Context, username string) error
	ApplySlice(ctx context.Context, username string, ramMB, cpuPercent int) error
}

type Server struct {
	cfg        config.Config
	store      *store.Store
	hosting    HostingManager
	files      *files.Manager
	templates  map[string]*template.Template
	engine     *gin.Engine
	devVersion string
}

type pageData struct {
	Title       string
	User        *store.User
	CSRF        string
	Error       string
	Username    string
	Domain      string
	PanelHost   string
	SFTPAddr    string
	SFTPHost    string
	SFTPPort    string
	WhatsAppURL string
	IsLanding   bool
	DevMode     bool
	Users       []store.User
	Target      *store.User
	FormRAM     int
	FormCPU     int
	FilesPath   string
	HasParent   bool
	ParentQuery string
	Breadcrumbs []breadcrumb
	Entries     []fileEntryView
	Usage       string
	Quota       string
	EditPath    string
	EditQuery   string
	EditContent string
	BackQuery   string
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
	templates, err := parseTemplates()
	if err != nil {
		return nil, err
	}
	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, fmt.Errorf("static fs: %w", err)
	}

	s := &Server{cfg: cfg, store: st, hosting: hosting, files: fm, templates: templates}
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
	engine.GET("/login", s.handleLoginGet)
	engine.POST("/login", s.handleLoginPost)
	engine.POST("/logout", s.withAuth(s.handleLogout))
	engine.GET("/dashboard", s.withAuth(s.handleDashboard))
	engine.GET("/account", s.withAuth(s.handleAccount))
	engine.GET("/files", s.withAuth(s.handleFiles))
	engine.POST("/files/mkdir", s.withAuth(s.handleFilesMkdir))
	engine.POST("/files/upload", s.withAuth(s.handleFilesUpload))
	engine.GET("/files/download", s.withAuth(s.handleFilesDownload))
	engine.GET("/files/edit", s.withAuth(s.handleFileEditGet))
	engine.POST("/files/edit", s.withAuth(s.handleFileEditPost))
	engine.POST("/files/rename", s.withAuth(s.handleFilesRename))
	engine.POST("/files/delete", s.withAuth(s.handleFilesDelete))
	engine.POST("/files/extract", s.withAuth(s.handleFilesExtract))

	engine.GET("/admin/users", s.withAdmin(s.handleAdminUsers))
	engine.POST("/admin/users", s.withAdmin(s.handleAdminUserCreate))
	engine.GET("/admin/users/:username", s.withAdmin(s.handleAdminUserDetail))
	engine.POST("/admin/users/:username/limits", s.withAdmin(s.handleAdminUserLimits))
	engine.POST("/admin/users/:username/password", s.withAdmin(s.handleAdminUserPassword))
	engine.POST("/admin/users/:username/status", s.withAdmin(s.handleAdminUserStatus))

	s.engine = engine
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return s.engine
}

func parseTemplates() (map[string]*template.Template, error) {
	pages := map[string][]string{
		"landing":     {"templates/layout.html", "templates/landing.html"},
		"login":       {"templates/layout.html", "templates/login.html"},
		"dashboard":   {"templates/layout.html", "templates/dashboard.html"},
		"account":     {"templates/layout.html", "templates/account.html"},
		"files":       {"templates/layout.html", "templates/files.html"},
		"file_edit":   {"templates/layout.html", "templates/file_edit.html"},
		"admin_users": {"templates/layout.html", "templates/admin_users.html"},
		"admin_user":  {"templates/layout.html", "templates/admin_user.html"},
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

func securityHeaders(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Referrer-Policy", "same-origin")
	c.Header("Content-Security-Policy", "default-src 'self'; style-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'self'")
	c.Next()
}

func (s *Server) render(c *gin.Context, status int, page string, data pageData) {
	data.DevMode = s.cfg.DevMode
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

	user, err := s.store.UserByUsername(c.Request.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		s.renderLogin(c, http.StatusUnauthorized, "Username atau password salah.", username)
		return
	}
	if err != nil {
		log.Printf("login lookup: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if user.Disabled || !auth.CheckPassword(user.PasswordHash, password) {
		s.renderLogin(c, http.StatusUnauthorized, "Username atau password salah.", username)
		return
	}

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
	expires := time.Now().Add(sessionTTL)
	if err := s.store.CreateSession(c.Request.Context(), auth.HashToken(token), user.ID, csrf, expires); err != nil {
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
	user, sess, err := s.store.SessionUser(r.Context(), tokenHash, time.Now())
	if err != nil {
		return store.User{}, store.Session{}, false
	}
	if user.Disabled {
		_ = s.store.DeleteSession(r.Context(), tokenHash)
		return store.User{}, store.Session{}, false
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
	s.render(c, http.StatusOK, "dashboard", pageData{
		Title:     "Dashboard",
		User:      &user,
		CSRF:      sess.CSRF,
		Domain:    s.cfg.Domain,
		PanelHost: s.cfg.PanelHost,
		SFTPAddr:  s.cfg.SFTPAddr,
	})
}

func (s *Server) handleAccount(c *gin.Context, user store.User, sess store.Session) {
	host, port := s.sftpHostPort()
	s.render(c, http.StatusOK, "account", pageData{
		Title:    "Akun",
		User:     &user,
		CSRF:     sess.CSRF,
		SFTPHost: host,
		SFTPPort: port,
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

func (s *Server) handleAdminUsers(c *gin.Context, current store.User, sess store.Session) {
	s.renderAdminUsers(c, current, sess, http.StatusOK, "", "", defaultRAMMB, defaultCPUPercent)
}

func (s *Server) renderAdminUsers(c *gin.Context, current store.User, sess store.Session, status int, errMsg, formUsername string, formRAM, formCPU int) {
	users, err := s.store.ListUsers(c.Request.Context())
	if err != nil {
		log.Printf("list users: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	s.render(c, status, "admin_users", pageData{
		Title:    "Kelola User",
		User:     &current,
		CSRF:     sess.CSRF,
		Error:    errMsg,
		Username: formUsername,
		FormRAM:  formRAM,
		FormCPU:  formCPU,
		Users:    users,
	})
}

func (s *Server) handleAdminUserCreate(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	username := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("username")))
	formRAM := formInt(c, "ram_mb", defaultRAMMB)
	formCPU := formInt(c, "cpu_percent", defaultCPUPercent)

	if err := validate.Username(username); err != nil {
		s.renderAdminUsers(c, current, sess, http.StatusBadRequest, err.Error(), username, formRAM, formCPU)
		return
	}
	ramMB, cpuPercent, err := parseLimits(c)
	if err != nil {
		s.renderAdminUsers(c, current, sess, http.StatusBadRequest, err.Error(), username, formRAM, formCPU)
		return
	}
	hash, err := auth.HashPassword(c.Request.PostFormValue("password"))
	if err != nil {
		s.renderAdminUsers(c, current, sess, http.StatusBadRequest, err.Error(), username, formRAM, formCPU)
		return
	}

	ctx := c.Request.Context()
	if _, err := s.store.CreateUser(ctx, username, hash, "user"); err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.renderAdminUsers(c, current, sess, http.StatusConflict, "Username sudah dipakai.", username, formRAM, formCPU)
			return
		}
		log.Printf("buat user %s: %v", username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.store.UpdateLimits(ctx, username, ramMB, cpuPercent); err != nil {
		_ = s.store.DeleteUser(ctx, username)
		log.Printf("set limit user %s: %v", username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}

	if err := s.hosting.ProvisionUser(ctx, username); err != nil {
		_ = s.store.DeleteUser(ctx, username)
		log.Printf("provision user %s: %v", username, err)
		s.renderAdminUsers(c, current, sess, http.StatusInternalServerError, "Gagal membuat OS user: "+err.Error(), username, formRAM, formCPU)
		return
	}
	if err := s.hosting.ApplySlice(ctx, username, ramMB, cpuPercent); err != nil {
		_ = s.store.DeleteUser(ctx, username)
		log.Printf("apply slice %s: %v", username, err)
		s.renderAdminUsers(c, current, sess, http.StatusInternalServerError, "Gagal menerapkan limit: "+err.Error(), username, formRAM, formCPU)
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
	ramMB, cpuPercent, err := parseLimits(c)
	if err != nil {
		s.renderAdminUser(c, current, sess, target, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.hosting.ApplySlice(c.Request.Context(), target.Username, ramMB, cpuPercent); err != nil {
		log.Printf("apply slice %s: %v", target.Username, err)
		s.renderAdminUser(c, current, sess, target, http.StatusInternalServerError, "Gagal menerapkan limit: "+err.Error())
		return
	}
	if err := s.store.UpdateLimits(c.Request.Context(), target.Username, ramMB, cpuPercent); err != nil {
		log.Printf("update limits %s: %v", target.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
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
	if err := s.store.SetDisabled(ctx, target.Username, disable); err != nil {
		log.Printf("set disabled %s: %v", target.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if disable {
		if err := s.store.DeleteSessionsForUser(ctx, target.ID); err != nil {
			log.Printf("hapus session user %s: %v", target.Username, err)
			c.String(http.StatusInternalServerError, "internal error")
			return
		}
	}
	c.Redirect(http.StatusSeeOther, "/admin/users/"+target.Username)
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
	s.render(c, status, "admin_user", pageData{
		Title:  "User " + target.Username,
		User:   &current,
		CSRF:   sess.CSRF,
		Error:  errMsg,
		Target: &target,
	})
}

func parseLimits(c *gin.Context) (int, int, error) {
	ramMB, err := strconv.Atoi(strings.TrimSpace(c.Request.PostFormValue("ram_mb")))
	if err != nil {
		return 0, 0, errors.New("RAM harus berupa angka")
	}
	cpuPercent, err := strconv.Atoi(strings.TrimSpace(c.Request.PostFormValue("cpu_percent")))
	if err != nil {
		return 0, 0, errors.New("CPU harus berupa angka")
	}
	if err := validate.Limits(ramMB, cpuPercent); err != nil {
		return 0, 0, err
	}
	return ramMB, cpuPercent, nil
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
