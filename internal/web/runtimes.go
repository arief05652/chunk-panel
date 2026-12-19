package web

import (
	"context"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/system"
)

const (
	uvLatestReleaseURL  = "https://api.github.com/repos/astral-sh/uv/releases/latest"
	nvmLatestReleaseURL = "https://api.github.com/repos/nvm-sh/nvm/releases/latest"
)

type runtimeView struct {
	Versions        system.RuntimeVersions
	UVVersion       string
	NVMVersion      string
	UVLatest        string
	NVMLatest       string
	UVUpdate        bool
	NVMUpdate       bool
	UpdateError     string
	Job             *runtimeJobView
	Log             string
	FormNodeVersion string
	FormPyVersion   string
}

func (s *Server) renderAdminRuntimes(c *gin.Context, current store.User, sess store.Session, status int, errMsg, formNode, formPy string) {
	ctx := c.Request.Context()
	view := runtimeView{
		Versions:        s.hosting.RuntimeVersions(),
		Job:             s.runtimeJobSnapshot(),
		Log:             s.readRuntimeLog(),
		FormNodeVersion: formNode,
		FormPyVersion:   formPy,
	}
	view.UVVersion, view.NVMVersion = s.hosting.RuntimeToolVersions(ctx)
	checkCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	uvLatest, uvErr := s.checkLatestURL(checkCtx, uvLatestReleaseURL)
	nvmLatest, nvmErr := s.checkLatestURL(checkCtx, nvmLatestReleaseURL)
	if uvErr == nil {
		view.UVLatest = uvLatest.TagName
		view.UVUpdate = isNewerVersion(uvLatest.TagName, view.UVVersion)
	}
	if nvmErr == nil {
		view.NVMLatest = nvmLatest.TagName
		view.NVMUpdate = isNewerVersion(nvmLatest.TagName, view.NVMVersion)
	}
	if uvErr != nil || nvmErr != nil {
		view.UpdateError = "Cek update tool gagal (GitHub tidak bisa diakses). Versi terpasang tetap bisa dilihat dan update manual tetap bisa dicoba."
	}
	s.render(c, status, "admin_runtimes", pageData{
		Title:   "Runtime",
		User:    &current,
		CSRF:    sess.CSRF,
		Active:  "admin_runtimes",
		Error:   errMsg,
		Runtime: view,
	})
}

func (s *Server) handleAdminRuntimes(c *gin.Context, current store.User, sess store.Session) {
	s.renderAdminRuntimes(c, current, sess, http.StatusOK, "", "", "")
}

func runtimeDisplayName(runtime string) string {
	switch runtime {
	case "node":
		return "Node.js"
	case "python":
		return "Python"
	default:
		return runtime
	}
}

func (s *Server) handleAdminRuntimeInstall(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	runtime := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("runtime")))
	version := strings.TrimSpace(c.Request.PostFormValue("version"))
	formNode, formPy := "", ""
	if runtime == "node" {
		formNode = version
	} else {
		formPy = version
	}
	if err := system.ValidateRuntimeInstall(runtime, version); err != nil {
		s.renderAdminRuntimes(c, current, sess, http.StatusBadRequest, err.Error(), formNode, formPy)
		return
	}
	action := "install " + runtimeDisplayName(runtime) + " " + version
	err := s.startRuntimeJob(action, func(ctx context.Context) error {
		return s.hosting.InstallRuntime(ctx, runtime, version)
	})
	if err != nil {
		s.renderAdminRuntimes(c, current, sess, http.StatusConflict, err.Error(), formNode, formPy)
		return
	}
	c.Redirect(http.StatusSeeOther, "/admin/runtimes?started=1")
}

func (s *Server) handleAdminRuntimeUninstall(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	runtime := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("runtime")))
	version := strings.TrimSpace(c.Request.PostFormValue("version"))
	if err := system.ValidateRuntimeInstall(runtime, version); err != nil {
		s.renderAdminRuntimes(c, current, sess, http.StatusBadRequest, err.Error(), "", "")
		return
	}
	versions := s.hosting.RuntimeVersions()
	var installed []string
	switch runtime {
	case "node":
		installed = versions.Node
	case "python":
		installed = versions.Python
	}
	if !slices.Contains(installed, version) {
		s.renderAdminRuntimes(c, current, sess, http.StatusBadRequest, runtimeDisplayName(runtime)+" versi "+version+" tidak terpasang.", "", "")
		return
	}
	if len(installed) <= 1 {
		s.renderAdminRuntimes(c, current, sess, http.StatusBadRequest, "Minimal satu versi "+runtimeDisplayName(runtime)+" harus tetap terpasang.", "", "")
		return
	}
	used, err := s.store.CountAppsByRuntimeVersion(c.Request.Context(), runtime, version)
	if err != nil {
		log.Printf("hitung app runtime %s %s: %v", runtime, version, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if used > 0 {
		s.renderAdminRuntimes(c, current, sess, http.StatusConflict, runtimeDisplayName(runtime)+" versi "+version+" masih dipakai "+strconv.Itoa(used)+" aplikasi. Hapus atau pindahkan aplikasi dulu.", "", "")
		return
	}
	action := "hapus " + runtimeDisplayName(runtime) + " " + version
	err = s.startRuntimeJob(action, func(ctx context.Context) error {
		return s.hosting.UninstallRuntime(ctx, runtime, version)
	})
	if err != nil {
		s.renderAdminRuntimes(c, current, sess, http.StatusConflict, err.Error(), "", "")
		return
	}
	c.Redirect(http.StatusSeeOther, "/admin/runtimes?started=1")
}

func (s *Server) handleAdminRuntimeUpdate(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	tool := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("tool")))
	if tool != "uv" && tool != "nvm" {
		s.renderAdminRuntimes(c, current, sess, http.StatusBadRequest, "Tool update harus uv atau nvm.", "", "")
		return
	}
	err := s.startRuntimeJob("update "+tool, func(ctx context.Context) error {
		return s.hosting.UpdateRuntimeTool(ctx, tool)
	})
	if err != nil {
		s.renderAdminRuntimes(c, current, sess, http.StatusConflict, err.Error(), "", "")
		return
	}
	c.Redirect(http.StatusSeeOther, "/admin/runtimes?started=1")
}

func (s *Server) handleAdminRuntimeStatus(c *gin.Context, _ store.User, _ store.Session) {
	c.Header("Cache-Control", "no-store")
	job := s.runtimeJobSnapshot()
	if job == nil {
		c.JSON(http.StatusOK, gin.H{"running": false, "done": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"running":     job.Running,
		"done":        job.Done,
		"action":      job.Action,
		"error":       job.Error,
		"message":     job.Message,
		"started_at":  job.StartedAt,
		"finished_at": job.FinishedAt,
	})
}
