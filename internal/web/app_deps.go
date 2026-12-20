package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/store"
)

type appDepsJob struct {
	Running    bool
	Done       bool
	Error      string
	Message    string
	Log        string
	StartedAt  time.Time
	FinishedAt time.Time
	Cancel     context.CancelFunc
}

type appDepsView struct {
	Running    bool   `json:"running"`
	Done       bool   `json:"done"`
	Error      string `json:"error,omitempty"`
	Message    string `json:"message"`
	Log        string `json:"log,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
}

func (s *Server) appDepsSnapshot(id int64) *appDepsView {
	s.appDepsMu.Lock()
	defer s.appDepsMu.Unlock()
	job := s.appDeps[id]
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

func (s *Server) startAppDepsJob(app store.App, user store.User) error {
	s.appDepsMu.Lock()
	if s.appDeps == nil {
		s.appDeps = map[int64]*appDepsJob{}
	}
	if job := s.appDeps[app.ID]; job != nil && job.Running {
		s.appDepsMu.Unlock()
		return errors.New("Install dependency untuk aplikasi ini masih berjalan.")
	}
	job := &appDepsJob{Running: true, Message: "Menyiapkan dependency...", StartedAt: s.now()}
	s.appDeps[app.ID] = job
	s.appDepsMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err := s.hosting.RefreshApp(ctx, user.Username, app.Label, app.Workdir, app.Command, app.Port, app.Runtime, app.RuntimeVersion)
		var output string
		if err == nil {
			output, err = s.hosting.InstallAppDependencies(ctx, user.Username, app.Workdir, app.Runtime, app.RuntimeVersion)
		}
		if err == nil {
			err = s.hosting.RestartApp(ctx, user.Username, app.Label)
		}
		if len(output) > 8192 {
			output = output[len(output)-8192:]
		}
		finished := s.now()
		s.appDepsMu.Lock()
		job.Running = false
		job.Done = true
		job.FinishedAt = finished
		job.Log = strings.TrimSpace(output)
		if err != nil {
			job.Error = err.Error()
			job.Message = "Gagal install dependency: " + err.Error()
		} else {
			job.Message = "Dependency terpasang dan aplikasi di-restart."
		}
		s.appDepsMu.Unlock()
	}()
	return nil
}

func (s *Server) handleAppInstallDeps(c *gin.Context, user store.User, sess store.Session) {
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
	if app.Runtime != "python" && app.Runtime != "node" && app.Runtime != "php" {
		s.renderApps(c, user, sess, http.StatusBadRequest, "Aplikasi ini tidak memakai runtime Python, Node.js, atau PHP.", "", "", "", "", "", "")
		return
	}
	if err := s.startAppDepsJob(app, user); err != nil {
		s.renderApps(c, user, sess, http.StatusConflict, err.Error(), "", "", "", "", "", "")
		return
	}
	c.Redirect(http.StatusSeeOther, "/apps?deps=started")
}

func (s *Server) handleAppDepsStatus(c *gin.Context, user store.User, _ store.Session) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Query("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ID aplikasi tidak valid."})
		return
	}
	if _, err := s.store.AppByIDForUser(c.Request.Context(), id, user.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.String(http.StatusNotFound, "not found")
			return
		}
		log.Printf("lookup app %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	view := s.appDepsSnapshot(id)
	if view == nil {
		view = &appDepsView{Done: false, Running: false, Message: "Belum ada proses install dependency."}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, view)
}
