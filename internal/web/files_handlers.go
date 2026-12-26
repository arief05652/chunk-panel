package web

import (
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/store"
)

type breadcrumb struct {
	Name  string
	Query string
}

type fileEntryView struct {
	files.Entry
	Query string
	Size  string
	Mod   string
	Kind  string
}

type fileTreeNode struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"`
	Kind string `json:"kind"`
}

func fileKind(entry files.Entry) string {
	if entry.IsDir {
		return "folder"
	}
	if entry.IsZip {
		return "archive"
	}
	ext := strings.ToLower(path.Ext(entry.Name))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico":
		return "image"
	case ".html", ".htm", ".css", ".js", ".ts", ".json", ".php", ".go", ".py", ".sh", ".yml", ".yaml", ".md", ".txt":
		return "code"
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx":
		return "document"
	default:
		return "file"
	}
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	units := []string{"KB", "MB", "GB", "TB"}
	for _, unit := range units {
		v /= 1024
		if v < 1024 || unit == "TB" {
			return fmt.Sprintf("%.1f %s", v, unit)
		}
	}
	return fmt.Sprintf("%.1f TB", v)
}

func fileErrorMessage(err error) string {
	switch {
	case errors.Is(err, files.ErrQuota):
		return "Kuota disk penuh. Hapus file lain atau minta admin menambah kuota."
	case errors.Is(err, files.ErrTooLarge):
		return "File terlalu besar."
	case errors.Is(err, files.ErrTooManyEntries):
		return "Arsip zip berisi lebih dari 25.000 file. Kecualikan folder vendor/node_modules."
	case errors.Is(err, files.ErrInvalidPath), errors.Is(err, files.ErrInvalidName):
		return "Nama atau path tidak valid."
	case errors.Is(err, files.ErrIsDir):
		return "Path adalah direktori."
	case errors.Is(err, files.ErrNotDir):
		return "Path bukan direktori."
	case errors.Is(err, files.ErrBinary):
		return "File biner tidak bisa diedit."
	case os.IsNotExist(err):
		return "File atau folder tidak ditemukan."
	case os.IsExist(err):
		return "File atau folder sudah ada."
	default:
		return "Operasi file gagal."
	}
}

func queryPath(clean string) string {
	if clean == "." || clean == "" {
		return ""
	}
	return clean
}

func buildBreadcrumbs(clean string) []breadcrumb {
	crumbs := []breadcrumb{{Name: "Home", Query: ""}}
	if clean == "." {
		return crumbs
	}
	cur := ""
	for _, part := range strings.Split(clean, "/") {
		if cur == "" {
			cur = part
		} else {
			cur = path.Join(cur, part)
		}
		crumbs = append(crumbs, breadcrumb{Name: part, Query: cur})
	}
	return crumbs
}

func parentPath(p string) string {
	clean, err := files.CleanPath(p)
	if err != nil || clean == "." {
		return "."
	}
	parent := path.Dir(clean)
	if parent == "." {
		return "."
	}
	return parent
}

func redirectFiles(c *gin.Context, dir string) {
	if dir == "" || dir == "." {
		c.Redirect(http.StatusSeeOther, "/files")
		return
	}
	c.Redirect(http.StatusSeeOther, "/files?path="+url.QueryEscape(dir))
}

func (s *Server) renderFiles(c *gin.Context, user store.User, sess store.Session, status int, p, errMsg string) {
	clean, err := files.CleanPath(p)
	if err != nil {
		if errMsg == "" {
			errMsg = fileErrorMessage(err)
		}
		clean = "."
		if status == http.StatusOK {
			status = http.StatusBadRequest
		}
	}
	entries, listErr := s.files.List(user.Username, clean)
	if listErr != nil {
		if errMsg == "" {
			errMsg = fileErrorMessage(listErr)
		}
		if status == http.StatusOK {
			status = http.StatusBadRequest
		}
		log.Printf("list file %s %s: %v", user.Username, clean, listErr)
		entries = nil
	}
	usage, usageErr := s.files.Usage(user.Username)
	if usageErr != nil {
		log.Printf("usage file %s: %v", user.Username, usageErr)
		if errMsg == "" {
			errMsg = "Gagal menghitung pemakaian disk."
		}
	}
	views := make([]fileEntryView, 0, len(entries))
	for _, entry := range entries {
		views = append(views, fileEntryView{
			Entry: entry,
			Query: entry.Path,
			Size:  formatBytes(entry.Size),
			Mod:   entry.ModTime.Format("2006-01-02 15:04"),
			Kind:  fileKind(entry),
		})
	}
	parent := parentPath(clean)
	parentQuery := queryPath(parent)
	s.render(c, status, "files", pageData{
		Title:       "File Manager",
		User:        &user,
		CSRF:        sess.CSRF,
		Active:      "files",
		Error:       errMsg,
		FilesPath:   clean,
		DiskBar:     usageBar(usage, int64(user.DiskMB)<<20),
		HasParent:   clean != ".",
		ParentQuery: parentQuery,
		Breadcrumbs: buildBreadcrumbs(clean),
		Entries:     views,
		Usage:       formatBytes(usage),
		Quota:       formatBytes(int64(user.DiskMB) << 20),
	})
}

func (s *Server) renderFileEdit(c *gin.Context, user store.User, sess store.Session, status int, p, content, errMsg string) {
	clean, err := files.CleanPath(p)
	if err != nil {
		clean = "."
	}
	dir := parentPath(clean)
	s.render(c, status, "file_edit", pageData{
		Title:       "Edit " + clean,
		User:        &user,
		CSRF:        sess.CSRF,
		Active:      "files",
		Error:       errMsg,
		EditPath:    clean,
		EditQuery:   queryPath(clean),
		EditContent: content,
		BackQuery:   queryPath(dir),
	})
}

func (s *Server) handleFiles(c *gin.Context, user store.User, sess store.Session) {
	p := c.Query("path")
	if _, err := files.CleanPath(p); err != nil {
		s.renderFiles(c, user, sess, http.StatusBadRequest, ".", fileErrorMessage(err))
		return
	}
	s.renderFiles(c, user, sess, http.StatusOK, p, "")
}

func (s *Server) handleFilesTree(c *gin.Context, user store.User, _ store.Session) {
	clean, err := files.CleanPath(c.Query("path"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": fileErrorMessage(err)})
		return
	}
	entries, err := s.files.List(user.Username, clean)
	if err != nil {
		status := http.StatusBadRequest
		if os.IsNotExist(err) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": fileErrorMessage(err)})
		return
	}
	nodes := make([]fileTreeNode, 0, len(entries))
	for _, entry := range entries {
		typ := "file"
		kind := fileKind(entry)
		if entry.IsDir {
			typ = "dir"
			kind = "dir"
		}
		nodes = append(nodes, fileTreeNode{
			Name: entry.Name,
			Path: entry.Path,
			Type: typ,
			Kind: kind,
		})
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"path": clean, "entries": nodes})
}

func (s *Server) handleFilesMkdir(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	dir := c.Request.PostFormValue("path")
	name := strings.TrimSpace(c.Request.PostFormValue("name"))
	if err := files.ValidateName(name); err != nil {
		s.renderFiles(c, user, sess, http.StatusBadRequest, dir, fileErrorMessage(err))
		return
	}
	clean, err := files.CleanPath(dir)
	if err != nil {
		s.renderFiles(c, user, sess, http.StatusBadRequest, ".", fileErrorMessage(err))
		return
	}
	target := name
	if clean != "." {
		target = path.Join(clean, name)
	}
	if err := s.files.Mkdir(user.Username, target); err != nil {
		log.Printf("mkdir %s %s: %v", user.Username, target, err)
		s.renderFiles(c, user, sess, http.StatusBadRequest, clean, fileErrorMessage(err))
		return
	}
	redirectFiles(c, clean)
}

func (s *Server) handleFilesCreate(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	dir := c.Request.PostFormValue("path")
	name := strings.TrimSpace(c.Request.PostFormValue("name"))
	if err := files.ValidateName(name); err != nil {
		s.renderFiles(c, user, sess, http.StatusBadRequest, dir, fileErrorMessage(err))
		return
	}
	clean, err := files.CleanPath(dir)
	if err != nil {
		s.renderFiles(c, user, sess, http.StatusBadRequest, ".", fileErrorMessage(err))
		return
	}
	target := name
	if clean != "." {
		target = path.Join(clean, name)
	}
	if err := s.files.CreateFile(user.Username, target, user.DiskMB); err != nil {
		log.Printf("create file %s %s: %v", user.Username, target, err)
		s.renderFiles(c, user, sess, http.StatusBadRequest, clean, fileErrorMessage(err))
		return
	}
	c.Redirect(http.StatusSeeOther, "/files/edit?path="+url.QueryEscape(target))
}

func uploadWantsJSON(c *gin.Context) bool {
	return strings.Contains(c.GetHeader("Accept"), "application/json")
}

func (s *Server) renderUploadError(c *gin.Context, user store.User, sess store.Session, status int, dir, msg string) {
	if uploadWantsJSON(c) {
		c.JSON(status, gin.H{"error": msg})
		return
	}
	s.renderFiles(c, user, sess, status, dir, msg)
}

func (s *Server) handleFilesUpload(c *gin.Context, user store.User, sess store.Session) {
	usage, err := s.files.Usage(user.Username)
	if err != nil {
		s.renderUploadError(c, user, sess, http.StatusInternalServerError, ".", fileErrorMessage(err))
		return
	}
	remaining := int64(user.DiskMB)<<20 - usage
	if remaining < 0 {
		remaining = 0
	}
	limit := files.MaxUploadBytes
	if remaining < limit {
		limit = remaining
	}
	// Batasi body multipart ke sisa kuota + overhead form agar tidak memenuhi /tmp.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+(1<<20))
	if err := c.Request.ParseMultipartForm(8 << 20); err != nil {
		var maxErr *http.MaxBytesError
		msg := "Form upload tidak valid."
		if errors.As(err, &maxErr) {
			msg = "File terlalu besar."
		}
		s.renderUploadError(c, user, sess, http.StatusBadRequest, ".", msg)
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if !s.checkSessionCSRF(c, sess) {
		return
	}
	dir := c.Request.FormValue("path")
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		s.renderUploadError(c, user, sess, http.StatusBadRequest, dir, "File wajib dipilih.")
		return
	}
	defer file.Close()
	filename := path.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
	if err := files.ValidateName(filename); err != nil {
		s.renderUploadError(c, user, sess, http.StatusBadRequest, dir, fileErrorMessage(err))
		return
	}
	clean, err := files.CleanPath(dir)
	if err != nil {
		s.renderUploadError(c, user, sess, http.StatusBadRequest, ".", fileErrorMessage(err))
		return
	}
	if _, err := s.files.Upload(user.Username, clean, filename, file, user.DiskMB); err != nil {
		log.Printf("upload %s %s/%s: %v", user.Username, clean, filename, err)
		s.renderUploadError(c, user, sess, http.StatusBadRequest, clean, fileErrorMessage(err))
		return
	}
	if uploadWantsJSON(c) {
		c.JSON(http.StatusOK, gin.H{"ok": true, "name": filename})
		return
	}
	redirectFiles(c, clean)
}

func (s *Server) handleFilesDownload(c *gin.Context, user store.User, _ store.Session) {
	f, err := s.files.OpenRead(user.Username, c.Query("path"))
	if err != nil {
		status := http.StatusInternalServerError
		if os.IsNotExist(err) {
			status = http.StatusNotFound
		} else if errors.Is(err, files.ErrInvalidPath) || errors.Is(err, files.ErrIsDir) {
			status = http.StatusBadRequest
		}
		c.String(status, fileErrorMessage(err))
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		c.String(http.StatusInternalServerError, "Operasi file gagal.")
		return
	}
	c.Header("Content-Type", "application/octet-stream")
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()}); cd != "" {
		c.Header("Content-Disposition", cd)
	} else {
		c.Header("Content-Disposition", "attachment")
	}
	c.Header("Cache-Control", "no-store")
	http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), f)
}

func (s *Server) handleFileEditGet(c *gin.Context, user store.User, sess store.Session) {
	p := c.Query("path")
	content, err := s.files.ReadText(user.Username, p)
	if err != nil {
		s.renderFiles(c, user, sess, http.StatusBadRequest, parentPath(p), fileErrorMessage(err))
		return
	}
	s.renderFileEdit(c, user, sess, http.StatusOK, p, content, "")
}

func (s *Server) handleFileEditPost(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostFormLimit(c, files.MaxTextBytes*4+(1<<20)) || !s.checkSessionCSRF(c, sess) {
		return
	}
	p := c.Request.PostFormValue("path")
	content := c.Request.PostFormValue("content")
	if err := s.files.WriteText(user.Username, p, content, user.DiskMB); err != nil {
		log.Printf("edit %s %s: %v", user.Username, p, err)
		s.renderFileEdit(c, user, sess, http.StatusBadRequest, p, content, fileErrorMessage(err))
		return
	}
	redirectFiles(c, parentPath(p))
}

func (s *Server) handleFilesRename(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	p := c.Request.PostFormValue("path")
	newName := strings.TrimSpace(c.Request.PostFormValue("new_name"))
	clean, err := files.CleanPath(p)
	if err != nil || clean == "." {
		msg := "Path tidak valid."
		if err != nil {
			msg = fileErrorMessage(err)
		}
		s.renderFiles(c, user, sess, http.StatusBadRequest, ".", msg)
		return
	}
	dir := parentPath(clean)
	if err := files.ValidateName(newName); err != nil {
		s.renderFiles(c, user, sess, http.StatusBadRequest, dir, fileErrorMessage(err))
		return
	}
	target := newName
	if dir != "." {
		target = path.Join(dir, newName)
	}
	if err := s.files.Rename(user.Username, clean, target); err != nil {
		log.Printf("rename %s %s -> %s: %v", user.Username, clean, target, err)
		s.renderFiles(c, user, sess, http.StatusBadRequest, dir, fileErrorMessage(err))
		return
	}
	redirectFiles(c, dir)
}

func (s *Server) handleFilesDelete(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	p := c.Request.PostFormValue("path")
	clean, err := files.CleanPath(p)
	if err != nil || clean == "." {
		msg := "Path tidak valid."
		if err != nil {
			msg = fileErrorMessage(err)
		}
		s.renderFiles(c, user, sess, http.StatusBadRequest, ".", msg)
		return
	}
	dir := parentPath(clean)
	if err := s.files.Remove(user.Username, clean, true); err != nil {
		log.Printf("delete %s %s: %v", user.Username, clean, err)
		s.renderFiles(c, user, sess, http.StatusBadRequest, dir, fileErrorMessage(err))
		return
	}
	redirectFiles(c, dir)
}

func (s *Server) handleFilesExtract(c *gin.Context, user store.User, sess store.Session) {
	if !s.parsePostForm(c) || !s.checkSessionCSRF(c, sess) {
		return
	}
	p := c.Request.PostFormValue("path")
	clean, err := files.CleanPath(p)
	if err != nil || clean == "." {
		msg := "Path tidak valid."
		if err != nil {
			msg = fileErrorMessage(err)
		}
		s.renderFiles(c, user, sess, http.StatusBadRequest, ".", msg)
		return
	}
	dir := parentPath(clean)
	dest := strings.TrimSpace(c.Request.PostFormValue("dest"))
	if dest != "" {
		cleanDest, err := files.CleanPath(dest)
		if err != nil {
			s.renderFiles(c, user, sess, http.StatusBadRequest, dir, fileErrorMessage(err))
			return
		}
		dir = cleanDest
	}
	stripTop := c.Request.PostFormValue("strip_top") == "1"
	if err := s.files.ExtractZipTo(user.Username, clean, dir, user.DiskMB, stripTop); err != nil {
		log.Printf("extract %s %s: %v", user.Username, clean, err)
		s.renderFiles(c, user, sess, http.StatusBadRequest, parentPath(clean), fileErrorMessage(err))
		return
	}
	redirectFiles(c, dir)
}
