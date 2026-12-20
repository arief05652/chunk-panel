package web

import (
	"context"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/store"
)

type adminSiteView struct {
	store.Site
	Hostname     string
	URL          string
	TypeLabel    string
	Location     string
	Port         int
	Running      bool
	StatusLabel  string
	RuntimeLabel string
}

func runtimeLabel(runtime, version string) string {
	switch runtime {
	case "node":
		if version != "" {
			return "Node.js " + version
		}
		return "Node.js"
	case "python":
		if version != "" {
			return "Python " + version
		}
		return "Python"
	case "php":
		if version != "" {
			return "PHP CLI " + version
		}
		return "PHP CLI"
	case "custom", "":
		return "Custom / System"
	default:
		return ""
	}
}

func (s *Server) adminSiteViews(ctx context.Context, sites []store.Site) []adminSiteView {
	views := make([]adminSiteView, 0, len(sites))
	for _, site := range sites {
		hostname := site.Label + "." + s.cfg.Domain
		view := adminSiteView{
			Site:      site,
			Hostname:  hostname,
			URL:       "https://" + hostname,
			Location:  site.DocRoot,
			TypeLabel: "Static",
		}
		switch site.Type {
		case "php":
			view.TypeLabel = frameworkLabel(site.Framework, site.Type)
			if site.PHPVersion != "" {
				view.TypeLabel += " " + site.PHPVersion
			}
		case "app":
			view.TypeLabel = "Aplikasi"
			app, err := s.store.AppBySiteID(ctx, site.ID)
			if err != nil {
				log.Printf("admin site app %s: %v", site.Label, err)
				view.StatusLabel = "Tidak diketahui"
				break
			}
			view.Location = app.Workdir
			view.Port = app.Port
			view.RuntimeLabel = runtimeLabel(app.Runtime, app.RuntimeVersion)
			app.Username = site.Username
			appView := s.appViewFor(ctx, app)
			view.Running = appView.Running
			view.StatusLabel = appView.StatusLabel
		}
		if view.StatusLabel == "" {
			if site.OwnerDisabled {
				view.StatusLabel = "Pemilik nonaktif"
			} else if !site.Enabled {
				view.StatusLabel = "Berhenti"
			} else {
				view.StatusLabel = "Aktif"
			}
		}
		views = append(views, view)
	}
	return views
}

func (s *Server) handleAdminSites(c *gin.Context, current store.User, sess store.Session) {
	sites, err := s.store.ListAllSites(c.Request.Context())
	if err != nil {
		log.Printf("list semua situs: %v", err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	s.render(c, http.StatusOK, "admin_sites", pageData{
		Title:      "Domain & Situs",
		User:       &current,
		CSRF:       sess.CSRF,
		Active:     "admin_sites",
		AdminSites: s.adminSiteViews(c.Request.Context(), sites),
	})
}
