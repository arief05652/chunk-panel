package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/validate"
)

type subdomainCheckResponse struct {
	Label     string `json:"label"`
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
	Message   string `json:"message"`
}

func (s *Server) handleSubdomainCheck(c *gin.Context, _ store.User, _ store.Session) {
	label := strings.ToLower(strings.TrimSpace(c.Query("label")))
	kind := strings.ToLower(strings.TrimSpace(c.Query("kind")))
	c.Header("Cache-Control", "no-store")
	if kind != "site" && kind != "app" {
		c.JSON(http.StatusBadRequest, subdomainCheckResponse{Label: label, Available: false, Reason: "invalid", Message: "Jenis subdomain tidak valid."})
		return
	}
	if label == "" {
		c.JSON(http.StatusOK, subdomainCheckResponse{Label: label, Available: false, Reason: "empty", Message: ""})
		return
	}
	if validate.IsReservedSubdomain(label, s.cfg.ReservedSubdomains) {
		c.JSON(http.StatusOK, subdomainCheckResponse{Label: label, Available: false, Reason: "reserved", Message: "Subdomain reserved dan tidak bisa dipakai."})
		return
	}
	if err := validate.SubdomainWithReserved(label, s.cfg.ReservedSubdomains); err != nil {
		c.JSON(http.StatusOK, subdomainCheckResponse{Label: label, Available: false, Reason: "invalid", Message: err.Error()})
		return
	}
	ctx := c.Request.Context()
	_, err := s.store.SiteByLabel(ctx, label)
	if err == nil {
		c.JSON(http.StatusOK, subdomainCheckResponse{Label: label, Available: false, Reason: "taken", Message: "Subdomain sudah dipakai."})
		return
	}
	if !errors.Is(err, store.ErrNotFound) {
		log.Printf("cek subdomain %s: %v", label, err)
		c.JSON(http.StatusInternalServerError, subdomainCheckResponse{Label: label, Available: false, Reason: "error", Message: "Gagal memeriksa subdomain."})
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	conflict, err := s.dnsConflict(checkCtx, s.cfg.Domain, label)
	cancel()
	if err != nil {
		log.Printf("cek DNS %s.%s: %v", label, s.cfg.Domain, err)
	}
	if conflict {
		c.JSON(http.StatusOK, subdomainCheckResponse{Label: label, Available: false, Reason: "dns", Message: "Subdomain sudah memiliki record DNS."})
		return
	}
	c.JSON(http.StatusOK, subdomainCheckResponse{Label: label, Available: true, Reason: "available", Message: "Subdomain tersedia."})
}
