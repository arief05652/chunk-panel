package web

import (
	"bytes"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/arief05652/chunk-panel/internal/fastcgi"
)

func (s *Server) servePHPMYAdmin(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "" && strings.ContainsRune(r.URL.Path, 0) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	root := s.phpMyAdminRoot
	if root == "" {
		http.NotFound(w, r)
		return
	}
	cleanURL := path.Clean("/" + r.URL.Path)
	if cleanURL == "/" {
		cleanURL = "/index.php"
	}
	rel := strings.TrimPrefix(cleanURL, "/")
	target := filepath.Join(root, filepath.FromSlash(rel))
	relCheck, err := filepath.Rel(root, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.EqualFold(filepath.Ext(target), ".php") {
		s.servePHPMYAdminPHP(w, r, root, target, cleanURL)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	f, err := os.Open(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (s *Server) servePHPMYAdminPHP(w http.ResponseWriter, r *http.Request, root, target, scriptName string) {
	var body io.Reader = r.Body
	contentLength := r.ContentLength
	if body != nil && contentLength < 0 {
		const maxBody = 64 << 20
		data, err := io.ReadAll(io.LimitReader(body, maxBody+1))
		if err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if len(data) > maxBody {
			http.Error(w, "Payload Too Large", http.StatusRequestEntityTooLarge)
			return
		}
		body = bytes.NewReader(data)
		contentLength = int64(len(data))
	}
	params := s.phpMyAdminParams(r, root, target, scriptName)
	if contentLength >= 0 {
		params["CONTENT_LENGTH"] = strconv.FormatInt(contentLength, 10)
	}
	tw := &trackingWriter{ResponseWriter: w}
	err := fastcgi.Serve(r.Context(), s.phpMyAdminSocket, tw, fastcgi.Request{Params: params, Body: body})
	if err != nil {
		log.Printf("phpmyadmin %s: %v", scriptName, err)
		if !tw.wroteHeader {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
		}
	}
}

func (s *Server) phpMyAdminParams(r *http.Request, root, target, scriptName string) map[string]string {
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
		"SCRIPT_FILENAME":   target,
		"DOCUMENT_ROOT":     root,
		"SERVER_NAME":       serverName,
		"SERVER_PORT":       serverPort,
		"REMOTE_ADDR":       remoteAddr,
		"HTTP_HOST":         r.Host,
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
