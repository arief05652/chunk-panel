package web

import (
	"archive/zip"
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/arief05652/chunk-panel/internal/auth"
)

func doMultipartRequest(t *testing.T, h http.Handler, target string, fields map[string]string, fileField, fileName string, content []byte, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if fileName != "" {
		fw, err := mw.CreateFormFile(fileField, fileName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, target, &buf)
	req.Host = "panel.chunk.my.id"
	req.Header.Set("Content-Type", mw.FormDataContentType())
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func zipBytes(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFileManagerHTTPFlow(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	cookie := loginAs(t, h, "admin", "password123")

	rec := doRequest(h, http.MethodGet, "/files", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "File Manager") || !strings.Contains(rec.Body.String(), "Folder kosong") {
		t.Fatalf("GET /files = %d %s", rec.Code, rec.Body.String())
	}
	csrf := extractCSRF(t, rec.Body.String())

	// Buat folder.
	rec = doRequest(h, http.MethodPost, "/files/mkdir", url.Values{
		"csrf_token": {csrf},
		"path":       {"."},
		"name":       {"site"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/files" {
		t.Fatalf("mkdir = %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// Upload file.
	rec = doMultipartRequest(t, h, "/files/upload", map[string]string{
		"csrf_token": csrf,
		"path":       "site",
	}, "file", "index.html", []byte("<h1>Halo</h1>"), []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/files?path=site" {
		t.Fatalf("upload = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(h, http.MethodGet, "/files?path=site", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "index.html") {
		t.Fatalf("list site = %d %s", rec.Code, rec.Body.String())
	}

	// Edit teks.
	rec = doRequest(h, http.MethodGet, "/files/edit?path=site/index.html", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Halo") {
		t.Fatalf("GET edit = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/files/edit", url.Values{
		"csrf_token": {csrf},
		"path":       {"site/index.html"},
		"content":    {"<h1>Baru</h1>"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/files?path=site" {
		t.Fatalf("POST edit = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=site/index.html", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || rec.Body.String() != "<h1>Baru</h1>" || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("download = %d %q %q", rec.Code, rec.Header().Get("Content-Disposition"), rec.Body.String())
	}

	// Rename.
	rec = doRequest(h, http.MethodPost, "/files/rename", url.Values{
		"csrf_token": {csrf},
		"path":       {"site/index.html"},
		"new_name":   {"home.html"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/files?path=site" {
		t.Fatalf("rename = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=site/home.html", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || rec.Body.String() != "<h1>Baru</h1>" {
		t.Fatalf("download setelah rename = %d %q", rec.Code, rec.Body.String())
	}

	// Upload dan extract zip.
	rec = doMultipartRequest(t, h, "/files/upload", map[string]string{
		"csrf_token": csrf,
		"path":       "site",
	}, "file", "bundle.zip", zipBytes(t, map[string]string{"bundle/hello.txt": "dari zip"}), []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("upload zip = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/files/extract", url.Values{
		"csrf_token": {csrf},
		"path":       {"site/bundle.zip"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/files?path=site" {
		t.Fatalf("extract = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=site/bundle/hello.txt", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || rec.Body.String() != "dari zip" {
		t.Fatalf("download hasil extract = %d %q", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/files?path=site", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "%252") {
		t.Fatalf("link file manager ter-escape ganda: %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "bundle.zip") || !strings.Contains(rec.Body.String(), ">Extract</button>") {
		t.Fatalf("tombol Extract untuk .zip tidak muncul: %d", rec.Code)
	}

	// Hapus file.
	rec = doRequest(h, http.MethodPost, "/files/delete", url.Values{
		"csrf_token": {csrf},
		"path":       {"site/home.html"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=site/home.html", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("download file terhapus = %d", rec.Code)
	}

	// Batas ukuran edit teks.
	rec = doRequest(h, http.MethodPost, "/files/edit", url.Values{
		"csrf_token": {csrf},
		"path":       {"site/index.html"},
		"content":    {strings.Repeat("a", int(1<<20)+1)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "File terlalu besar") {
		t.Fatalf("edit terlalu besar = %d", rec.Code)
	}

	// CSRF dan traversal.
	rec = doRequest(h, http.MethodPost, "/files/mkdir", url.Values{
		"path": {"."},
		"name": {"tanpa-csrf"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("mkdir tanpa csrf = %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/files?path=..", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET traversal = %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=../admin/site/home.html", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("download traversal = %d", rec.Code)
	}
}

func TestFileManagerCrossUserIsolation(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/files", adminCookie)
	rec := doRequest(h, http.MethodPost, "/files/mkdir", url.Values{
		"csrf_token": {csrf},
		"path":       {"."},
		"name":       {"rahasia"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("mkdir admin = %d", rec.Code)
	}
	rec = doMultipartRequest(t, h, "/files/upload", map[string]string{
		"csrf_token": csrf,
		"path":       "rahasia",
	}, "file", "admin.txt", []byte("punya admin"), []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("upload admin = %d", rec.Code)
	}

	hash, err := auth.HashPassword("password123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.CreateUser(context.Background(), "alice", hash, "user"); err != nil {
		t.Fatal(err)
	}
	aliceCookie := loginAs(t, h, "alice", "password123")
	rec = doRequest(h, http.MethodGet, "/files", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "rahasia") {
		t.Fatalf("alice melihat file admin: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=../admin/rahasia/admin.txt", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("alice download file admin = %d", rec.Code)
	}
}
