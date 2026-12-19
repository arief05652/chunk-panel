package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/store"
)

const (
	defaultUpdateBin    = "/usr/local/bin/chunk-panel"
	defaultUpdateConfig = "/etc/hosting-panel/config.env"
	latestReleaseURL    = "https://api.github.com/repos/arief05652/chunk-panel/releases/latest"
	maxUpdateLogBytes   = 4096
)

type releaseInfo struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

type updateView struct {
	CurrentVersion string
	LatestVersion  string
	ReleaseURL     string
	Available      bool
	Error          string
	Log            string
	Started        bool
	UpdateReady    bool
}

func fetchLatestRelease(ctx context.Context) (releaseInfo, error) {
	return fetchLatestReleaseURL(ctx, latestReleaseURL)
}

func fetchLatestReleaseURL(ctx context.Context, url string) (releaseInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return releaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "chunk-panel")
	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return releaseInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return releaseInfo{}, fmt.Errorf("GitHub API status %d", resp.StatusCode)
	}
	var info releaseInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil {
		return releaseInfo{}, err
	}
	info.TagName = strings.TrimSpace(info.TagName)
	if info.TagName == "" {
		return releaseInfo{}, errors.New("tag release terbaru kosong")
	}
	return info, nil
}

func parseVersion(v string) []int {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	out := make([]int, len(parts))
	for i, part := range parts {
		n, _ := strconv.Atoi(part)
		out[i] = n
	}
	return out
}

func isNewerVersion(latest, current string) bool {
	latest = strings.TrimSpace(latest)
	current = strings.TrimSpace(current)
	if latest == "" || latest == "dev" {
		return false
	}
	if current == "" || current == "dev" {
		return true
	}
	if latest == current {
		return false
	}
	lp, cp := parseVersion(latest), parseVersion(current)
	n := len(lp)
	if len(cp) > n {
		n = len(cp)
	}
	for i := 0; i < n; i++ {
		var l, c int
		if i < len(lp) {
			l = lp[i]
		}
		if i < len(cp) {
			c = cp[i]
		}
		if l != c {
			return l > c
		}
	}
	return false
}

func (s *Server) updateReady() bool {
	info, err := os.Stat(s.updateBin)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

func (s *Server) readUpdateLog() string {
	f, err := os.Open(filepath.Join(s.cfg.DataDir, "update.log"))
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	offset := int64(0)
	if info.Size() > maxUpdateLogBytes {
		offset = info.Size() - maxUpdateLogBytes
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, maxUpdateLogBytes))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func startUpdateScript(bin, configPath, logPath string) error {
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	logFile.Close()

	// Jalankan di transient unit systemd agar tidak ikut terbunuh saat hosting-panel.service di-stop.
	if systemdRun, err := exec.LookPath("systemd-run"); err == nil {
		// sleep 2 memberi waktu response HTTP selesai sebelum updater mulai bekerja.
		cmd := exec.Command(systemdRun, "--unit=chunk-panel-updater", "--collect", "--quiet",
			"/bin/sh", "-c", `sleep 2; exec "$1" update --yes --config "$2" >> "$3" 2>&1`, "_", bin, configPath, logPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			if msg := strings.TrimSpace(string(out)); msg != "" {
				return fmt.Errorf("systemd-run: %w: %s", err, msg)
			}
			return fmt.Errorf("systemd-run: %w", err)
		}
		return nil
	}

	// Fallback development tanpa systemd-run.
	logFile, err = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "update", "--yes", "--config", configPath)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return err
	}
	go func() {
		defer logFile.Close()
		_ = cmd.Wait()
	}()
	return nil
}

func (s *Server) renderUpdatePage(c *gin.Context, current store.User, sess store.Session, status int, errMsg string, started bool) {
	view := updateView{
		CurrentVersion: s.version,
		Started:        started,
		UpdateReady:    s.updateReady(),
		Log:            s.readUpdateLog(),
		Error:          errMsg,
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 6*time.Second)
	defer cancel()
	release, err := s.checkLatest(ctx)
	if err != nil {
		if view.Error == "" {
			view.Error = "Gagal cek update: " + err.Error()
		}
	} else {
		view.LatestVersion = release.TagName
		view.ReleaseURL = release.HTMLURL
		view.Available = isNewerVersion(release.TagName, view.CurrentVersion)
	}
	s.render(c, status, "admin_update", pageData{
		Title:  "Update Panel",
		User:   &current,
		CSRF:   sess.CSRF,
		Active: "admin_update",
		Update: view,
	})
}

func (s *Server) handleAdminUpdateGet(c *gin.Context, current store.User, sess store.Session) {
	s.renderUpdatePage(c, current, sess, http.StatusOK, "", c.Query("started") == "1")
}

func (s *Server) handleAdminUpdateStatus(c *gin.Context, _ store.User, _ store.Session) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"current_version": s.version})
}

func (s *Server) handleAdminUpdatePost(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	if !s.updateReady() {
		s.renderUpdatePage(c, current, sess, http.StatusBadRequest,
			"Binary update belum terpasang di "+s.updateBin+". Jalankan install.sh --upgrade atau update manual lewat SSH.", false)
		return
	}
	logPath := filepath.Join(s.cfg.DataDir, "update.log")
	if err := s.startUpdate(s.updateBin, s.updateConfig, logPath); err != nil {
		log.Printf("mulai update panel: %v", err)
		s.renderUpdatePage(c, current, sess, http.StatusInternalServerError, "Gagal memulai update: "+err.Error(), false)
		return
	}
	c.Redirect(http.StatusSeeOther, "/admin/update?started=1")
}
