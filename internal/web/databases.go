package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/secret"
	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/system"
	"github.com/arief05652/chunk-panel/internal/validate"
)

type databaseView struct {
	store.Database
}

func generateDBPassword() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Server) ensureDBAccount(ctx context.Context, user store.User) (store.User, string, error) {
	if user.DBPasswordEnc != "" {
		password, err := secret.Decrypt(s.dbKey, user.DBPasswordEnc)
		if err == nil {
			return user, password, nil
		}
		log.Printf("dekripsi password database %s: %v", user.Username, err)
	}
	password, err := generateDBPassword()
	if err != nil {
		return user, "", err
	}
	if err := s.hosting.EnsureDatabaseUser(ctx, user.Username, password); err != nil {
		return user, "", err
	}
	encrypted, err := secret.Encrypt(s.dbKey, password)
	if err != nil {
		return user, "", err
	}
	if err := s.store.SetDBPassword(ctx, user.Username, encrypted); err != nil {
		return user, "", err
	}
	user.DBPasswordEnc = encrypted
	return user, password, nil
}

func (s *Server) phpMyAdminURL() string {
	return "https://" + phpMyAdminHostPrefix + s.cfg.Domain
}

func (s *Server) handleDatabases(c *gin.Context, user store.User, sess store.Session) {
	notice := ""
	switch c.Query("created") {
	case "1":
		notice = "Database berhasil dibuat."
	case "deleted":
		notice = "Database dihapus."
	}
	if c.Query("password") == "1" {
		notice = "Password database berhasil direset. Gunakan password baru untuk phpMyAdmin."
	}
	errMsg := ""
	if c.Query("error") != "" {
		errMsg = "Login phpMyAdmin gagal. Coba buka lagi dari menu Database."
	}
	s.renderDatabases(c, user, sess, http.StatusOK, errMsg, notice)
}

func (s *Server) renderDatabases(c *gin.Context, user store.User, sess store.Session, status int, errMsg, notice string) {
	ctx := c.Request.Context()
	user, password, err := s.ensureDBAccount(ctx, user)
	if err != nil {
		log.Printf("siapkan akun database %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "Gagal menyiapkan akun database: "+err.Error())
		return
	}
	dbs, err := s.store.ListDatabasesByUser(ctx, user.ID)
	if err != nil {
		log.Printf("list database %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	views := make([]databaseView, 0, len(dbs))
	for _, d := range dbs {
		views = append(views, databaseView{Database: d})
	}
	s.render(c, status, "databases", pageData{
		Title:         "Database",
		User:          &user,
		CSRF:          sess.CSRF,
		Active:        "databases",
		Error:         errMsg,
		Notice:        notice,
		Databases:     views,
		DBUsername:    system.DBUsername(user.Username),
		DBPassword:    password,
		DBUsage:       len(views),
		DBMax:         user.MaxDatabases,
		DBBar:         usageBar(int64(len(views)), int64(user.MaxDatabases)),
		PHPMYAdminURL: s.phpMyAdminURL(),
	})
}

func (s *Server) handleDatabaseCreate(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	label := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("label")))
	if err := validate.DatabaseLabel(label); err != nil {
		s.renderDatabases(c, user, sess, http.StatusBadRequest, err.Error(), "")
		return
	}
	ctx := c.Request.Context()
	count, err := s.store.CountDatabasesByUser(ctx, user.ID)
	if err != nil {
		log.Printf("hitung database %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if count >= user.MaxDatabases {
		s.renderDatabases(c, user, sess, http.StatusBadRequest, "Kuota database sudah penuh. Minta admin menambah batas database.", "")
		return
	}
	user, password, err := s.ensureDBAccount(ctx, user)
	if err != nil {
		log.Printf("siapkan akun database %s: %v", user.Username, err)
		s.renderDatabases(c, user, sess, http.StatusInternalServerError, "Gagal menyiapkan akun database: "+err.Error(), "")
		return
	}
	dbName := system.DBName(user.Username, label)
	db, err := s.store.CreateDatabase(ctx, user.ID, label, dbName)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.renderDatabases(c, user, sess, http.StatusConflict, "Nama database sudah dipakai.", "")
			return
		}
		log.Printf("simpan database %s: %v", dbName, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.hosting.CreateDatabase(ctx, user.Username, label, password); err != nil {
		_ = s.store.DeleteDatabase(ctx, db.ID, user.ID)
		log.Printf("buat database %s: %v", dbName, err)
		s.renderDatabases(c, user, sess, http.StatusInternalServerError, "Gagal membuat database: "+err.Error(), "")
		return
	}
	c.Redirect(http.StatusSeeOther, "/databases?created=1")
}

func (s *Server) handleDatabaseDelete(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		s.renderDatabases(c, user, sess, http.StatusBadRequest, "ID database tidak valid.", "")
		return
	}
	ctx := c.Request.Context()
	db, err := s.store.DatabaseByIDForUser(ctx, id, user.ID)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		log.Printf("lookup database %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.hosting.DropDatabase(ctx, user.Username, db.Label); err != nil {
		log.Printf("hapus database %s: %v", db.DBName, err)
		s.renderDatabases(c, user, sess, http.StatusInternalServerError, "Gagal menghapus database: "+err.Error(), "")
		return
	}
	if err := s.store.DeleteDatabase(ctx, db.ID, user.ID); err != nil {
		log.Printf("hapus record database %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	c.Redirect(http.StatusSeeOther, "/databases?deleted=1")
}

func (s *Server) handleDatabasePassword(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	ctx := c.Request.Context()
	user, _, err := s.ensureDBAccount(ctx, user)
	if err != nil {
		log.Printf("siapkan akun database %s: %v", user.Username, err)
		s.renderDatabases(c, user, sess, http.StatusInternalServerError, "Gagal menyiapkan akun database: "+err.Error(), "")
		return
	}
	password, err := generateDBPassword()
	if err != nil {
		log.Printf("buat password database %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.hosting.SetDatabasePassword(ctx, user.Username, password); err != nil {
		log.Printf("reset password database %s: %v", user.Username, err)
		s.renderDatabases(c, user, sess, http.StatusInternalServerError, "Gagal reset password database: "+err.Error(), "")
		return
	}
	encrypted, err := secret.Encrypt(s.dbKey, password)
	if err != nil {
		log.Printf("enkripsi password database %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.store.SetDBPassword(ctx, user.Username, encrypted); err != nil {
		log.Printf("simpan password database %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	s.invalidateSSOTokens(user.ID)
	c.Redirect(http.StatusSeeOther, "/databases?password=1")
}

func (s *Server) handleDatabasePHPMYAdmin(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	ctx := c.Request.Context()
	user, _, err := s.ensureDBAccount(ctx, user)
	if err != nil {
		log.Printf("siapkan akun database %s: %v", user.Username, err)
		s.renderDatabases(c, user, sess, http.StatusInternalServerError, "Gagal menyiapkan akun database: "+err.Error(), "")
		return
	}
	token, err := auth.NewToken()
	if err != nil {
		log.Printf("buat token SSO %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	now := s.now()
	s.ssoMu.Lock()
	for key, entry := range s.ssoTokens {
		if !entry.Expires.After(now) {
			delete(s.ssoTokens, key)
		}
	}
	s.ssoTokens[auth.HashToken(token)] = ssoToken{UserID: user.ID, Expires: now.Add(ssoTokenTTL)}
	s.ssoMu.Unlock()
	target := s.phpMyAdminURL() + "/chunk-signon.php?token=" + url.QueryEscape(token)
	c.Redirect(http.StatusSeeOther, target)
}

func (s *Server) invalidateSSOTokens(userID int64) {
	s.ssoMu.Lock()
	defer s.ssoMu.Unlock()
	for key, entry := range s.ssoTokens {
		if entry.UserID == userID {
			delete(s.ssoTokens, key)
		}
	}
}

func (s *Server) handleSSOExchange(c *gin.Context) {
	if !s.parsePostForm(c) {
		return
	}
	c.Header("Cache-Control", "no-store")
	if !auth.Equal(s.ssoSecret, c.GetHeader("X-Panel-SSO")) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	token := strings.TrimSpace(c.Request.PostFormValue("token"))
	if token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid token"})
		return
	}
	key := auth.HashToken(token)
	now := s.now()
	s.ssoMu.Lock()
	entry, ok := s.ssoTokens[key]
	if ok {
		delete(s.ssoTokens, key)
	}
	s.ssoMu.Unlock()
	if !ok || !entry.Expires.After(now) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid token"})
		return
	}
	user, err := s.store.UserByID(c.Request.Context(), entry.UserID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (user.Disabled || user.Role != "user")) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid user"})
		return
	}
	if err != nil {
		log.Printf("SSO lookup user %d: %v", entry.UserID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	if user.DBPasswordEnc == "" {
		c.JSON(http.StatusConflict, gin.H{"error": "database account not ready"})
		return
	}
	password, err := secret.Decrypt(s.dbKey, user.DBPasswordEnc)
	if err != nil {
		log.Printf("SSO dekripsi password %s: %v", user.Username, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"username": system.DBUsername(user.Username),
		"password": password,
	})
}
