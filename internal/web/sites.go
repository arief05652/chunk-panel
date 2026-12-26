package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/fastcgi"
	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/validate"
)

type siteView struct {
	store.Site
	Hostname       string
	URL            string
	TypeLabel      string
	FrameworkLabel string
}

func (s *Server) handleSites(c *gin.Context, user store.User, sess store.Session) {
	notice := ""
	switch c.Query("created") {
	case "1":
		notice = "Situs berhasil dibuat."
	case "deleted":
		notice = "Situs dihapus."
	case "renamed":
		notice = "Subdomain berhasil diganti."
	}
	s.renderSites(c, user, sess, http.StatusOK, "", "", "static", "", "static", "", notice)
}

func (s *Server) renderSites(c *gin.Context, user store.User, sess store.Session, status int, errMsg, formLabel, formType, formPHPVersion, formFramework, formDocRoot, notice string) {
	if formType != "php" {
		formType = "static"
	}
	if formFramework == "" {
		formFramework = formType
	}
	versions := s.hosting.RuntimeVersions()
	if formPHPVersion == "" && len(versions.PHP) > 0 {
		formPHPVersion = versions.PHP[0]
	}
	sites, err := s.store.ListSitesByUser(c.Request.Context(), user.ID)
	if err != nil {
		log.Printf("list sites %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	subdomainUsed, err := s.store.CountSitesByUser(c.Request.Context(), user.ID)
	if err != nil {
		log.Printf("hitung subdomain %s: %v", user.Username, err)
		subdomainUsed = 0
	}
	views := make([]siteView, 0, len(sites))
	for _, site := range sites {
		if site.Type == "app" {
			continue
		}
		hostname := site.Label + "." + s.cfg.Domain
		views = append(views, siteView{
			Site:           site,
			Hostname:       hostname,
			URL:            "https://" + hostname,
			TypeLabel:      frameworkLabel(site.Framework, site.Type),
			FrameworkLabel: frameworkLabel(site.Framework, site.Type),
		})
	}
	s.render(c, status, "sites", pageData{
		Title:          "Situs Web",
		User:           &user,
		CSRF:           sess.CSRF,
		Active:         "sites",
		Error:          errMsg,
		Notice:         notice,
		Domain:         s.cfg.Domain,
		FormLabel:      formLabel,
		FormType:       formType,
		FormPHPVersion: formPHPVersion,
		FormFramework:  formFramework,
		FormDocRoot:    formDocRoot,
		Frameworks:     siteFrameworkOptions,
		PHPVersions:    versions.PHP,
		Sites:          views,
		SubdomainUsed:  subdomainUsed,
		SubdomainMax:   user.MaxSubdomains,
	})
}

func (s *Server) handleSiteCreate(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	label := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("label")))
	rawType := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("type")))
	frameworkKey := strings.ToLower(strings.TrimSpace(c.Request.PostFormValue("framework")))
	phpVersion := strings.TrimSpace(c.Request.PostFormValue("php_version"))
	customDocRoot := strings.TrimSpace(c.Request.PostFormValue("docroot"))
	siteType := "static"
	framework := "static"
	subdir := ""
	if frameworkKey != "" {
		opt, ok := siteFrameworkByKey(frameworkKey)
		if !ok {
			s.renderSites(c, user, sess, http.StatusBadRequest, "Framework situs tidak dikenal.", label, "static", phpVersion, "static", customDocRoot, "")
			return
		}
		framework = opt.Key
		siteType = opt.Type
		subdir = opt.Subdir
		if opt.Key == "custom" {
			clean, valid := validCustomDocRoot(customDocRoot)
			if !valid {
				s.renderSites(c, user, sess, http.StatusBadRequest, "Document root custom tidak valid. Gunakan subfolder relatif tanpa .. atau path absolut.", label, "php", phpVersion, framework, customDocRoot, "")
				return
			}
			subdir = clean
		}
	} else {
		if rawType == "" {
			rawType = "static"
		}
		if rawType != "static" && rawType != "php" {
			s.renderSites(c, user, sess, http.StatusBadRequest, "Tipe site harus static atau php.", label, "static", phpVersion, "static", customDocRoot, "")
			return
		}
		siteType = rawType
		framework = rawType
	}
	if err := validate.SubdomainWithReserved(label, s.cfg.ReservedSubdomains); err != nil {
		s.renderSites(c, user, sess, http.StatusBadRequest, err.Error(), label, siteType, phpVersion, framework, customDocRoot, "")
		return
	}
	if siteType == "php" {
		versions := s.hosting.RuntimeVersions().PHP
		if len(versions) == 0 {
			s.renderSites(c, user, sess, http.StatusBadRequest, "PHP-FPM belum tersedia di server.", label, siteType, phpVersion, framework, customDocRoot, "")
			return
		}
		if phpVersion == "" {
			phpVersion = versions[0]
		}
		if !slices.Contains(versions, phpVersion) {
			s.renderSites(c, user, sess, http.StatusBadRequest, "Versi PHP tidak tersedia di server.", label, siteType, phpVersion, framework, customDocRoot, "")
			return
		}
	} else {
		phpVersion = ""
	}

	ctx := c.Request.Context()
	count, err := s.store.CountSitesByUser(ctx, user.ID)
	if err != nil {
		log.Printf("hitung subdomain %s: %v", user.Username, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	if count >= user.MaxSubdomains {
		s.renderSites(c, user, sess, http.StatusBadRequest, "Kuota subdomain sudah penuh. Minta admin menambah batas subdomain.", label, siteType, phpVersion, framework, customDocRoot, "")
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	conflict, err := s.dnsConflict(checkCtx, s.cfg.Domain, label)
	cancel()
	if err != nil {
		log.Printf("cek DNS %s.%s: %v", label, s.cfg.Domain, err)
	}
	if conflict {
		s.renderSites(c, user, sess, http.StatusConflict, "Subdomain sudah memiliki record DNS.", label, siteType, phpVersion, framework, customDocRoot, "")
		return
	}

	baseRoot := path.Join("sites", label)
	docRoot := baseRoot
	if subdir != "" {
		docRoot = path.Join(baseRoot, subdir)
	}
	site, err := s.store.CreateSiteWithOptions(ctx, user.ID, label, siteType, docRoot, phpVersion, framework)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.renderSites(c, user, sess, http.StatusConflict, "Subdomain sudah dipakai.", label, siteType, phpVersion, framework, customDocRoot, "")
			return
		}
		log.Printf("buat site %s: %v", label, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	createdRoot := false
	cleanup := func(removeRoot bool) {
		if removeRoot && createdRoot {
			_ = s.files.Remove(user.Username, baseRoot, true)
		}
		_ = s.store.DeleteSite(ctx, site.ID, user.ID)
	}
	if err := s.files.Mkdir(user.Username, "sites"); err != nil && !os.IsExist(err) {
		cleanup(false)
		s.renderSites(c, user, sess, http.StatusInternalServerError, "Gagal membuat folder situs: "+fileErrorMessage(err), label, siteType, phpVersion, framework, customDocRoot, "")
		return
	}
	if err := s.files.Mkdir(user.Username, baseRoot); err != nil {
		cleanup(false)
		s.renderSites(c, user, sess, http.StatusInternalServerError, "Gagal membuat folder situs: "+fileErrorMessage(err), label, siteType, phpVersion, framework, customDocRoot, "")
		return
	}
	createdRoot = true
	if docRoot != baseRoot {
		if err := s.files.Mkdir(user.Username, docRoot); err != nil && !os.IsExist(err) {
			cleanup(true)
			s.renderSites(c, user, sess, http.StatusInternalServerError, "Gagal membuat document root: "+fileErrorMessage(err), label, siteType, phpVersion, framework, customDocRoot, "")
			return
		}
	}
	if siteType == "php" {
		if err := s.hosting.ApplyPHP(ctx, user.Username, user.RAMMB, phpVersion); err != nil {
			cleanup(true)
			log.Printf("apply php %s: %v", user.Username, err)
			s.renderSites(c, user, sess, http.StatusInternalServerError, "Gagal menyiapkan PHP-FPM: "+err.Error(), label, siteType, phpVersion, framework, customDocRoot, "")
			return
		}
	}
	c.Redirect(http.StatusSeeOther, "/sites?created=1")
}

func (s *Server) handleSiteDelete(c *gin.Context, user store.User, sess store.Session) {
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
		c.String(http.StatusBadRequest, "Gunakan menu Aplikasi untuk menghapus app.")
		return
	}
	if remover, ok := s.hosting.(siteHosting); ok {
		if err := remover.RemoveSiteServices(ctx, user.Username, site.Label); err != nil {
			log.Printf("hapus layanan situs %s/%s: %v", user.Username, site.Label, err)
		}
	}
	if err := s.store.DeleteSite(ctx, site.ID, user.ID); err != nil {
		log.Printf("hapus site %d: %v", id, err)
		c.String(http.StatusInternalServerError, "internal error")
		return
	}
	baseRoot := path.Join("sites", site.Label)
	if err := s.files.Remove(user.Username, baseRoot, true); err != nil && !os.IsNotExist(err) {
		log.Printf("hapus folder situs %s %s: %v", user.Username, baseRoot, err)
	}
	if site.Type == "php" {
		sites, listErr := s.store.ListSitesByUser(ctx, user.ID)
		if listErr != nil {
			log.Printf("cek php tersisa %s: %v", user.Username, listErr)
		} else {
			stillUsed := false
			for _, remaining := range sites {
				if remaining.Type == "php" && remaining.PHPVersion == site.PHPVersion {
					stillUsed = true
					break
				}
			}
			if !stillUsed {
				if err := s.hosting.DisablePHPVersion(ctx, user.Username, site.PHPVersion); err != nil {
					log.Printf("disable php %s %s: %v", user.Username, site.PHPVersion, err)
				}
			}
		}
	}
	c.Redirect(http.StatusSeeOther, "/sites?deleted=1")
}

func normalizeHost(raw string) string {
	host := strings.TrimSpace(raw)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	host = strings.TrimSuffix(host, ".")
	return strings.ToLower(host)
}

func (s *Server) routeHost(w http.ResponseWriter, r *http.Request) {
	host := normalizeHost(r.Host)
	if host == "" {
		http.NotFound(w, r)
		return
	}
	if host == strings.ToLower(s.cfg.PanelHost) || host == "localhost" || host == "127.0.0.1" || host == "::1" {
		s.engine.ServeHTTP(w, r)
		return
	}
	suffix := "." + strings.ToLower(s.cfg.Domain)
	if !strings.HasSuffix(host, suffix) {
		http.NotFound(w, r)
		return
	}
	label := strings.TrimSuffix(host, suffix)
	if label == "db" {
		s.servePHPMYAdmin(w, r)
		return
	}
	if label == "" || strings.Contains(label, ".") || validate.IsReservedSubdomain(label, s.cfg.ReservedSubdomains) {
		http.NotFound(w, r)
		return
	}
	s.serveSite(w, r, label)
}

func defaultDNSConflict(ctx context.Context, domain, label string) (bool, error) {
	fqdn := label + "." + domain
	addrs, err := net.DefaultResolver.LookupHost(ctx, fqdn)
	if err != nil || len(addrs) == 0 {
		return false, nil
	}
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return false, err
	}
	probe := "chunk-panel-probe-" + hex.EncodeToString(b[:]) + "." + domain
	base, err := net.DefaultResolver.LookupHost(ctx, probe)
	if err != nil || len(base) == 0 {
		return true, nil
	}
	sort.Strings(addrs)
	sort.Strings(base)
	return !slices.Equal(addrs, base), nil
}

func (s *Server) serveSite(w http.ResponseWriter, r *http.Request, label string) {
	site, err := s.store.SiteByLabel(r.Context(), label)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("lookup site %s: %v", label, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if site.OwnerDisabled {
		http.NotFound(w, r)
		return
	}
	if !site.Enabled {
		http.Error(w, "Situs sedang dihentikan.", http.StatusServiceUnavailable)
		return
	}
	in := &countingReader{r: r.Body}
	r.Body = in
	out := &trafficWriter{ResponseWriter: w}
	w = out
	defer func() { s.recordSiteTraffic(site.UserID, in.n, out.written) }()
	if site.Type == "app" {
		s.serveAppSite(w, r, site)
		return
	}
	if site.Type != "static" && site.Type != "php" {
		http.NotFound(w, r)
		return
	}
	if strings.ContainsRune(r.URL.Path, 0) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	cleanURL := path.Clean("/" + r.URL.Path)
	relURL := strings.TrimPrefix(cleanURL, "/")
	if deniedSitePath(site, relURL) {
		http.NotFound(w, r)
		return
	}
	scriptRel, scriptName, pathInfo, info, found := s.resolveSiteFile(site, relURL)
	if !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	if strings.EqualFold(path.Ext(scriptRel), ".php") {
		if site.Type != "php" {
			http.NotFound(w, r)
			return
		}
		s.serveSitePHP(w, r, site, scriptRel, scriptName, pathInfo)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	f, err := s.files.OpenRead(site.Username, scriptRel)
	if err != nil {
		if os.IsNotExist(err) {
			http.NotFound(w, r)
			return
		}
		log.Printf("buka file site %s %s: %v", site.Label, scriptRel, err)
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	http.ServeContent(w, r, path.Base(scriptRel), info.ModTime(), f)
}

func siteScriptName(docRoot, fileRel string) string {
	rel := strings.TrimPrefix(fileRel, docRoot)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return "/"
	}
	return "/" + rel
}

func deniedSitePath(site store.Site, relURL string) bool {
	clean := strings.TrimPrefix(path.Clean("/"+relURL), "/")
	if clean == "" || clean == "." {
		return false
	}
	parts := strings.Split(clean, "/")
	if parts[0] == ".well-known" {
		return false
	}
	for _, part := range parts {
		lower := strings.ToLower(part)
		if strings.HasPrefix(part, ".") {
			return true
		}
		switch lower {
		case "vendor", "node_modules", "composer.json", "composer.lock", "artisan", "package.json", "package-lock.json", "yarn.lock", "pnpm-lock.yaml":
			return true
		}
	}
	if site.Framework == "codeigniter3" {
		switch parts[0] {
		case "application", "system":
			return true
		}
	}
	return false
}

func (s *Server) resolveSiteFile(site store.Site, relURL string) (scriptRel, scriptName, pathInfo string, info fs.FileInfo, found bool) {
	docRoot := site.DocRoot
	target := path.Join(docRoot, relURL)
	fallback := func() (string, string, string, fs.FileInfo, bool) {
		if site.Type != "php" {
			return "", "", "", nil, false
		}
		index := path.Join(docRoot, "index.php")
		fi, err := s.files.Stat(site.Username, index)
		if err != nil || !fi.Mode().IsRegular() {
			return "", "", "", nil, false
		}
		infoPath := "/" + relURL
		if relURL == "" {
			infoPath = "/"
		}
		return index, "/index.php", infoPath, fi, true
	}

	fi, err := s.files.Stat(site.Username, target)
	if err != nil {
		return fallback()
	}
	if fi.IsDir() {
		candidates := []string{"index.html"}
		if site.Type == "php" {
			candidates = []string{"index.php", "index.html"}
		}
		for _, name := range candidates {
			p := path.Join(target, name)
			candidate, err := s.files.Stat(site.Username, p)
			if err == nil && candidate.Mode().IsRegular() {
				return p, siteScriptName(docRoot, p), "", candidate, true
			}
		}
		return fallback()
	}
	if !fi.Mode().IsRegular() {
		return "", "", "", nil, false
	}
	return target, siteScriptName(docRoot, target), "", fi, true
}

func (s *Server) serveSitePHP(w http.ResponseWriter, r *http.Request, site store.Site, scriptRel, scriptName, pathInfo string) {
	var body io.Reader = r.Body
	contentLength := r.ContentLength
	if body != nil && contentLength < 0 {
		const maxPHPBody = 64 << 20
		data, err := io.ReadAll(io.LimitReader(body, maxPHPBody+1))
		if err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if len(data) > maxPHPBody {
			http.Error(w, "Payload Too Large", http.StatusRequestEntityTooLarge)
			return
		}
		body = bytes.NewReader(data)
		contentLength = int64(len(data))
	}
	params := s.phpParams(r, site, scriptRel, scriptName, pathInfo)
	if contentLength >= 0 {
		params["CONTENT_LENGTH"] = strconv.FormatInt(contentLength, 10)
	}
	tw := &trackingWriter{ResponseWriter: w}
	err := fastcgi.Serve(r.Context(), s.phpSocket(site.Username, site.PHPVersion), tw, fastcgi.Request{Params: params, Body: body})
	if err != nil {
		log.Printf("php site %s: %v", site.Label, err)
		if !tw.wroteHeader {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
		}
	}
}

func (s *Server) phpParams(r *http.Request, site store.Site, scriptRel, scriptName, pathInfo string) map[string]string {
	docRootAbs := filepath.Join(s.cfg.HostingRoot, site.Username, filepath.FromSlash(site.DocRoot))
	scriptAbs := filepath.Join(s.cfg.HostingRoot, site.Username, filepath.FromSlash(scriptRel))
	serverName := normalizeHost(r.Host)
	serverPort := "80"
	if _, port, err := net.SplitHostPort(r.Host); err == nil && port != "" {
		serverPort = port
	} else if r.TLS != nil {
		serverPort = "443"
	}
	https := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	remoteAddr := r.RemoteAddr
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		remoteAddr = host
	}
	params := map[string]string{
		"GATEWAY_INTERFACE": "CGI/1.1",
		"SERVER_SOFTWARE":   "Chunk Panel",
		"SERVER_PROTOCOL":   r.Proto,
		"REQUEST_METHOD":    r.Method,
		"REQUEST_URI":       r.URL.RequestURI(),
		"QUERY_STRING":      r.URL.RawQuery,
		"SCRIPT_NAME":       scriptName,
		"SCRIPT_FILENAME":   scriptAbs,
		"DOCUMENT_ROOT":     docRootAbs,
		"SERVER_NAME":       serverName,
		"SERVER_PORT":       serverPort,
		"REMOTE_ADDR":       remoteAddr,
		"HTTP_HOST":         r.Host,
	}
	if pathInfo != "" {
		params["PATH_INFO"] = pathInfo
	}
	if https {
		params["HTTPS"] = "on"
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		params["CONTENT_TYPE"] = ct
	}
	for name, values := range r.Header {
		lower := strings.ToLower(name)
		if lower == "content-type" || lower == "content-length" || isHopByHopHeader(lower) {
			continue
		}
		key := "HTTP_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
		params[key] = strings.Join(values, ", ")
	}
	return params
}

func isHopByHopHeader(lower string) bool {
	switch lower {
	case "connection", "keep-alive", "proxy-connection", "transfer-encoding", "upgrade", "trailer", "te":
		return true
	}
	return false
}

type trackingWriter struct {
	http.ResponseWriter
	wroteHeader bool
	status      int
}

func (t *trackingWriter) WriteHeader(code int) {
	if t.wroteHeader {
		return
	}
	t.wroteHeader = true
	t.status = code
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackingWriter) Write(p []byte) (int, error) {
	if !t.wroteHeader {
		t.WriteHeader(http.StatusOK)
	}
	return t.ResponseWriter.Write(p)
}
