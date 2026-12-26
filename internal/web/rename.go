package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/validate"
)

// renameSiteLabel mengganti subdomain situs/app milik user: pindah folder, unit systemd, lalu record DB.
func (s *Server) renameSiteLabel(ctx context.Context, user store.User, site store.Site, newLabel string) error {
	newLabel = strings.ToLower(strings.TrimSpace(newLabel))
	if err := validate.SubdomainWithReserved(newLabel, s.cfg.ReservedSubdomains); err != nil {
		return err
	}
	if newLabel == site.Label {
		return errors.New("Subdomain baru sama dengan subdomain lama.")
	}
	if _, err := s.store.SiteByLabel(ctx, newLabel); err == nil {
		return errors.New("Subdomain sudah dipakai.")
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	conflict, err := s.dnsConflict(checkCtx, s.cfg.Domain, newLabel)
	cancel()
	if err != nil {
		log.Printf("cek DNS %s.%s: %v", newLabel, s.cfg.Domain, err)
	}
	if conflict {
		return errors.New("Subdomain sudah memiliki record DNS.")
	}

	oldBase := path.Join("sites", site.Label)
	newBase := path.Join("sites", newLabel)
	newDocRoot := site.DocRoot
	newWorkdir := ""
	isApp := site.Type == "app"
	var app store.App
	if isApp {
		app, err = s.store.AppBySiteID(ctx, site.ID)
		if err != nil {
			return errors.New("Data aplikasi tidak ditemukan.")
		}
		if app.Workdir == path.Join("apps", site.Label) {
			newWorkdir = path.Join("apps", newLabel)
			newDocRoot = newWorkdir
			oldBase = path.Join("apps", site.Label)
			newBase = newWorkdir
		}
	} else if site.DocRoot == oldBase {
		newDocRoot = newBase
	} else if strings.HasPrefix(site.DocRoot, oldBase+"/") {
		newDocRoot = newBase + strings.TrimPrefix(site.DocRoot, oldBase)
	}

	if oldBase != newBase {
		if err := s.files.Rename(user.Username, oldBase, newBase); err != nil && !os.IsNotExist(err) {
			return errors.New("Gagal memindahkan folder: " + err.Error())
		}
	}

	if isApp {
		workdir := app.Workdir
		if newWorkdir != "" {
			workdir = newWorkdir
		}
		status, _ := s.hosting.AppStatus(ctx, user.Username, app.Label)
		if err := s.hosting.RefreshApp(ctx, user.Username, newLabel, workdir, app.Command, app.Port, app.Runtime, app.RuntimeVersion); err != nil {
			return errors.New("Gagal menyiapkan aplikasi: " + err.Error())
		}
		if err := s.hosting.DisableApp(ctx, user.Username, app.Label); err != nil {
			return errors.New("Gagal menghentikan aplikasi lama: " + err.Error())
		}
		if status == "active" {
			if err := s.hosting.StartApp(ctx, user.Username, newLabel); err != nil {
				return errors.New("Aplikasi gagal dijalankan dengan nama baru: " + err.Error())
			}
		}
	} else if site.QueueEnabled || site.SchedulerEnabled {
		if h, ok := s.hosting.(siteHosting); ok {
			if err := h.ApplySiteServices(ctx, user.Username, newLabel, site.PHPVersion, site.QueueEnabled, site.SchedulerEnabled); err != nil {
				return errors.New("Gagal menyiapkan layanan situs: " + err.Error())
			}
			if err := h.RemoveSiteServices(ctx, user.Username, site.Label); err != nil {
				log.Printf("hapus layanan situs lama %s/%s: %v", user.Username, site.Label, err)
			}
		}
	}

	if err := s.store.RenameSiteLabel(ctx, site.ID, newLabel, newDocRoot, newWorkdir); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return errors.New("Subdomain sudah dipakai.")
		}
		return errors.New("Gagal menyimpan subdomain baru: " + err.Error())
	}
	return nil
}

func (s *Server) handleSiteRename(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		s.renderSites(c, user, sess, http.StatusBadRequest, "ID situs tidak valid.", "", "static", "", "static", "", "")
		return
	}
	ctx := c.Request.Context()
	site, err := s.store.SiteByIDForUser(ctx, id, user.ID)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		log.Printf("lookup site %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if site.Type == "app" {
		c.String(http.StatusBadRequest, "Gunakan menu Aplikasi untuk mengganti subdomain app.")
		return
	}
	if err := s.renameSiteLabel(ctx, user, site, c.Request.PostFormValue("label")); err != nil {
		s.renderSites(c, user, sess, http.StatusBadRequest, err.Error(), "", "static", "", "static", "", "")
		return
	}
	c.Redirect(http.StatusSeeOther, "/sites?renamed=1")
}

func (s *Server) handleAppRename(c *gin.Context, user store.User, sess store.Session) {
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
	site, err := s.store.SiteByIDForUser(ctx, app.SiteID, user.ID)
	if err != nil {
		log.Printf("lookup site app %d: %v", app.ID, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.renameSiteLabel(ctx, user, site, c.Request.PostFormValue("label")); err != nil {
		s.renderApps(c, user, sess, http.StatusBadRequest, err.Error(), "", "", "", "", "", "")
		return
	}
	c.Redirect(http.StatusSeeOther, "/apps?renamed=1")
}

func (s *Server) handleAdminSiteRename(c *gin.Context, current store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	target, ok := s.lookupTarget(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(c.Request.PostFormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		s.renderAdminUser(c, current, sess, target, http.StatusBadRequest, "ID situs tidak valid.")
		return
	}
	ctx := c.Request.Context()
	site, err := s.store.SiteByIDForUser(ctx, id, target.ID)
	if errors.Is(err, store.ErrNotFound) {
		c.String(http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		log.Printf("lookup site %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.renameSiteLabel(ctx, target, site, c.Request.PostFormValue("label")); err != nil {
		s.renderAdminUser(c, current, sess, target, http.StatusBadRequest, err.Error())
		return
	}
	c.Redirect(http.StatusSeeOther, "/admin/users/"+target.Username)
}
