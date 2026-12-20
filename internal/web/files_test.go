package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func doMultipartRequest(t *testing.T, h http.Handler, target string, fields map[string]string, fileField, fileName string, content []byte, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return doMultipartRequestHeaders(t, h, target, fields, fileField, fileName, content, cookies, nil)
}

func doMultipartRequestHeaders(t *testing.T, h http.Handler, target string, fields map[string]string, fileField, fileName string, content []byte, cookies []*http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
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
	for k, v := range headers {
		req.Header.Set(k, v)
	}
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
	createSiteUser(t, env, "alice")
	cookie := loginAs(t, h, "alice", "password123")

	rec := doRequest(h, http.MethodGet, "/files", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "File Manager") || !strings.Contains(rec.Body.String(), "masih kosong") {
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
	if !strings.Contains(rec.Body.String(), "bundle.zip") || !strings.Contains(rec.Body.String(), ">Extract</button>") || !strings.Contains(rec.Body.String(), "data-extract-dialog") {
		t.Fatalf("tombol Extract untuk .zip tidak muncul: %d", rec.Code)
	}

	// Extract ke folder tujuan dan buang folder induk zip.
	rec = doMultipartRequest(t, h, "/files/upload", map[string]string{
		"csrf_token": csrf,
		"path":       "site",
	}, "file", "laravel.zip", zipBytes(t, map[string]string{"pkg/artisan": "#!/usr/bin/env php"}), []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("upload laravel.zip = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/files/extract", url.Values{
		"csrf_token": {csrf},
		"path":       {"site/laravel.zip"},
		"dest":       {"site/target"},
		"strip_top":  {"1"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/files?path=site%2Ftarget" {
		t.Fatalf("extract dest = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=site/target/artisan", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || rec.Body.String() != "#!/usr/bin/env php" {
		t.Fatalf("download hasil extract dest = %d %q", rec.Code, rec.Body.String())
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

func TestFileManagerTreeAndEditorAssets(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler

	rec := doRequest(h, http.MethodGet, "/api/files/tree?path=.", nil, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("tree tanpa login = %d %q", rec.Code, rec.Header().Get("Location"))
	}

	createSiteUser(t, env, "alice")
	createSiteUser(t, env, "bob")
	aliceCookie := loginAs(t, h, "alice", "password123")
	aliceCSRF := pageCSRF(t, h, "/files", aliceCookie)
	rec = doRequest(h, http.MethodPost, "/files/mkdir", url.Values{
		"csrf_token": {aliceCSRF}, "path": {"."}, "name": {"site"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("mkdir tree = %d", rec.Code)
	}
	rec = doMultipartRequest(t, h, "/files/upload", map[string]string{
		"csrf_token": aliceCSRF, "path": "site",
	}, "file", "index.html", []byte("<h1>Halo</h1>"), []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("upload tree = %d", rec.Code)
	}

	tree := func(path string) (int, []fileTreeNode, string) {
		rec := doRequest(h, http.MethodGet, "/api/files/tree?path="+url.QueryEscape(path), nil, []*http.Cookie{aliceCookie})
		var payload struct {
			Entries []fileTreeNode `json:"entries"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &payload)
		return rec.Code, payload.Entries, rec.Body.String()
	}
	code, entries, raw := tree(".")
	if code != http.StatusOK || len(entries) != 1 || entries[0].Name != "site" || entries[0].Type != "dir" || entries[0].Path != "site" {
		t.Fatalf("tree root = %d %+v %s", code, entries, raw)
	}
	code, entries, raw = tree("site")
	if code != http.StatusOK || len(entries) != 1 || entries[0].Name != "index.html" || entries[0].Type != "file" || entries[0].Kind != "code" {
		t.Fatalf("tree site = %d %+v %s", code, entries, raw)
	}
	code, _, _ = tree("..")
	if code != http.StatusBadRequest {
		t.Fatalf("tree traversal = %d", code)
	}

	// User lain tidak melihat isi home alice.
	bobCookie := loginAs(t, h, "bob", "password123")
	rec = doRequest(h, http.MethodGet, "/api/files/tree?path=.", nil, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"site"`) {
		t.Fatalf("tree isolasi user = %d %s", rec.Code, rec.Body.String())
	}

	// Halaman files dan editor memuat sidebar tree + form editor.
	rec = doRequest(h, http.MethodGet, "/files", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-file-tree") || !strings.Contains(rec.Body.String(), "data-tree-list") {
		t.Fatalf("files tanpa tree: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/files/edit?path=site/index.html", nil, []*http.Cookie{aliceCookie})
	body := rec.Body.String()
	for _, want := range []string{"data-file-tree", "data-file-edit", "data-editor-input", "data-editor-shell", `name="content"`, `src="/static/editor.js?`} {
		if !strings.Contains(body, want) {
			t.Fatalf("halaman edit tidak memuat %q: %d", want, rec.Code)
		}
	}
	for _, asset := range []string{"/static/editor.js", "/static/logo.png"} {
		rec = doRequest(h, http.MethodGet, asset, nil, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() < 1000 {
			t.Fatalf("asset %s = %d %d byte", asset, rec.Code, rec.Body.Len())
		}
	}
}

func TestFileManagerCreateFileAndJSONUpload(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	createSiteUser(t, env, "alice")
	cookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/files", cookie)

	rec := doRequest(h, http.MethodGet, "/files", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "File baru") || !strings.Contains(rec.Body.String(), "Tarik &amp; lepas") {
		t.Fatalf("form file manager tidak lengkap: %d %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(h, http.MethodPost, "/files/create", url.Values{
		"csrf_token": {csrf},
		"path":       {"."},
		"name":       {"catatan.txt"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/files/edit?path=catatan.txt" {
		t.Fatalf("create file = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/files/edit?path=catatan.txt", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Edit File") {
		t.Fatalf("edit file baru = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/files/create", url.Values{
		"csrf_token": {csrf},
		"path":       {"."},
		"name":       {"catatan.txt"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "sudah ada") {
		t.Fatalf("create file duplikat = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/files/create", url.Values{
		"path": {"."},
		"name": {"tanpa-csrf.txt"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create file tanpa csrf = %d", rec.Code)
	}

	rec = doMultipartRequestHeaders(t, h, "/files/upload", map[string]string{
		"csrf_token": csrf,
		"path":       ".",
	}, "file", "halo.txt", []byte("isi json"), []*http.Cookie{cookie}, map[string]string{"Accept": "application/json"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("upload json = %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=halo.txt", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || rec.Body.String() != "isi json" {
		t.Fatalf("file hasil upload json = %d %q", rec.Code, rec.Body.String())
	}
	rec = doMultipartRequestHeaders(t, h, "/files/upload", map[string]string{
		"csrf_token": csrf,
		"path":       ".",
	}, "file", "", nil, []*http.Cookie{cookie}, map[string]string{"Accept": "application/json"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), "File wajib dipilih") {
		t.Fatalf("upload json tanpa file = %d %q %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestFileManagerCrossUserIsolation(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	createSiteUser(t, env, "bob")
	createSiteUser(t, env, "alice")
	bobCookie := loginAs(t, h, "bob", "password123")
	csrf := pageCSRF(t, h, "/files", bobCookie)
	rec := doRequest(h, http.MethodPost, "/files/mkdir", url.Values{
		"csrf_token": {csrf},
		"path":       {"."},
		"name":       {"rahasia"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("mkdir bob = %d", rec.Code)
	}
	rec = doMultipartRequest(t, h, "/files/upload", map[string]string{
		"csrf_token": csrf,
		"path":       "rahasia",
	}, "file", "bob.txt", []byte("punya bob"), []*http.Cookie{bobCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("upload bob = %d", rec.Code)
	}

	aliceCookie := loginAs(t, h, "alice", "password123")
	rec = doRequest(h, http.MethodGet, "/files", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "rahasia") {
		t.Fatalf("alice melihat file bob: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/files/download?path=../bob/rahasia/bob.txt", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("alice download file bob = %d", rec.Code)
	}
}
