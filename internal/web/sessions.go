package web

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/store"
)

type sessionView struct {
	store.ActiveSession
	Client     string
	LoginAt    string
	LastSeenAt string
	ExpiresAt  string
	IsCurrent  bool
}

func describeUserAgent(ua string) string {
	lower := strings.ToLower(ua)
	browser := "Browser"
	switch {
	case strings.Contains(lower, "edg/"):
		browser = "Edge"
	case strings.Contains(lower, "opr/"), strings.Contains(lower, "opera"):
		browser = "Opera"
	case strings.Contains(lower, "firefox/"):
		browser = "Firefox"
	case strings.Contains(lower, "chrome/"), strings.Contains(lower, "crios/"):
		browser = "Chrome"
	case strings.Contains(lower, "safari/"):
		browser = "Safari"
	case strings.Contains(lower, "curl/"):
		browser = "curl"
	case lower == "":
		browser = "Tidak diketahui"
	}
	osName := ""
	switch {
	case strings.Contains(lower, "android"):
		osName = "Android"
	case strings.Contains(lower, "iphone"), strings.Contains(lower, "ipad"):
		osName = "iOS"
	case strings.Contains(lower, "windows"):
		osName = "Windows"
	case strings.Contains(lower, "mac os"), strings.Contains(lower, "macintosh"):
		osName = "macOS"
	case strings.Contains(lower, "linux"):
		osName = "Linux"
	}
	if osName == "" {
		return browser
	}
	return browser + " di " + osName
}

func parseSessionCreated(value string) time.Time {
	value = strings.TrimSpace(value)
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, value, time.UTC); err == nil {
			return t
		}
	}
	return time.Time{}
}

func formatSessionTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("02 Jan 2006 15:04")
}

func sessionViewFromActive(sess store.ActiveSession, currentHash string) sessionView {
	created := parseSessionCreated(sess.CreatedAt)
	if created.IsZero() {
		created = sess.LastSeen
	}
	return sessionView{
		ActiveSession: sess,
		Client:        describeUserAgent(sess.UserAgent),
		LoginAt:       formatSessionTime(created),
		LastSeenAt:    formatSessionTime(sess.LastSeen),
		ExpiresAt:     formatSessionTime(sess.ExpiresAt),
		IsCurrent:     currentHash != "" && sess.TokenHash == currentHash,
	}
}

func sessionViewFromCurrent(user store.User, sess store.Session) *sessionView {
	if sess.TokenHash == "" {
		return nil
	}
	active := store.ActiveSession{
		TokenHash: sess.TokenHash,
		UserID:    user.ID,
		Username:  user.Username,
		Role:      user.Role,
		IP:        sess.IP,
		UserAgent: sess.UserAgent,
		LastSeen:  sess.LastSeen,
		CreatedAt: sess.CreatedAt,
		ExpiresAt: sess.ExpiresAt,
	}
	view := sessionViewFromActive(active, sess.TokenHash)
	view.IsCurrent = true
	return &view
}

func activeSessionMessage(sess store.ActiveSession) string {
	view := sessionViewFromActive(sess, "")
	ip := sess.IP
	if ip == "" {
		ip = "IP tidak diketahui"
	}
	return fmt.Sprintf("Akun ini sedang dipakai di perangkat lain (%s, %s, login %s). Logout dulu di perangkat tersebut atau minta admin memaksa logout.", ip, view.Client, view.LoginAt)
}

func (s *Server) handleAdminSessions(c *gin.Context, current store.User, sess store.Session) {
	sessions, err := s.store.ListActiveSessions(c.Request.Context(), s.now())
	if err != nil {
		log.Printf("list sesi aktif: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	views := make([]sessionView, 0, len(sessions))
	for _, item := range sessions {
		views = append(views, sessionViewFromActive(item, sess.TokenHash))
	}
	notice := ""
	if c.Query("revoked") == "1" {
		notice = "Sesi berhasil dipaksa logout."
	}
	s.render(c, http.StatusOK, "admin_sessions", pageData{
		Title:          "Sesi Aktif",
		User:           &current,
		CSRF:           sess.CSRF,
		Active:         "admin_sessions",
		Notice:         notice,
		Sessions:       views,
		CurrentSession: sessionViewFromCurrent(current, sess),
	})
}

func (s *Server) handleAdminSessionLogout(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	username := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("username")))
	target, err := s.store.UserByUsername(c.Request.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		log.Printf("lookup sesi %s: %v", username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if _, err := s.store.DeleteSessionByUserID(c.Request.Context(), target.ID); err != nil {
		log.Printf("hapus sesi %s: %v", username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if target.ID == current.ID {
		s.clearSessionCookie(c)
		c.Redirect(http.StatusSeeOther, "/login")
		return
	}
	c.Redirect(http.StatusSeeOther, "/admin/sessions?revoked=1")
}
