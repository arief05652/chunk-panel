package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arief05652/chunk-panel/internal/auth"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v0.1.1", "v0.1.0", true},
		{"v0.1.0", "v0.1.0", false},
		{"v0.1.0", "v0.1.1", false},
		{"v0.2.0", "v0.1.9", true},
		{"v1.0.0", "v0.9.9", true},
		{"v0.1.1", "dev", true},
		{"v0.1.1", "", true},
		{"dev", "v0.1.0", false},
	}
	for _, tc := range cases {
		if got := isNewerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("isNewerVersion(%q, %q) = %v, mau %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestAdminUpdatePageAndActions(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	env.server.version = "v0.1.0"
	env.server.updateScript = filepath.Join(t.TempDir(), "chunk-panel-update")
	env.server.checkLatest = func(context.Context) (releaseInfo, error) {
		return releaseInfo{TagName: "v0.1.1", HTMLURL: "https://example.test/releases/v0.1.1"}, nil
	}

	adminCookie := loginAs(t, h, "admin", "password123")
	rec := doRequest(h, http.MethodGet, "/admin/update", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/update = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Update Panel", "v0.1.0", "v0.1.1", "Update tersedia", "Script update belum terpasang", `data-current-version="v0.1.0"`, "Chunk Panel v0.1.0"} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman update tidak memuat %q", want)
		}
	}
	if !strings.Contains(body, `href="/admin/update"`) {
		t.Error("menu Update Panel tidak ada di sidebar")
	}

	// Status endpoint hanya untuk admin dan mengembalikan versi saat ini.
	rec = doRequest(h, http.MethodGet, "/admin/update/status", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"current_version":"v0.1.0"`) {
		t.Fatalf("GET /admin/update/status = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/admin/update/status", nil, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status tanpa login = %d, mau redirect", rec.Code)
	}

	// User biasa tidak boleh akses halaman/aksi update.
	hash, err := auth.HashPassword("password123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.CreateUser(context.Background(), "alice", hash, "user"); err != nil {
		t.Fatal(err)
	}
	aliceCookie := loginAs(t, h, "alice", "password123")
	rec = doRequest(h, http.MethodGet, "/admin/update", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user biasa GET /admin/update = %d, mau 403", rec.Code)
	}
	rec = doRequest(h, http.MethodPost, "/admin/update", url.Values{}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user biasa POST /admin/update = %d, mau 403", rec.Code)
	}

	csrf := pageCSRF(t, h, "/admin/update", adminCookie)
	// Tanpa CSRF ditolak.
	rec = doRequest(h, http.MethodPost, "/admin/update", url.Values{}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST update tanpa CSRF = %d, mau 403", rec.Code)
	}

	// Script belum terpasang.
	env.server.updateScript = filepath.Join(t.TempDir(), "chunk-panel-update")
	rec = doRequest(h, http.MethodPost, "/admin/update", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Script update belum terpasang") {
		t.Fatalf("POST update tanpa script = %d %s", rec.Code, rec.Body.String())
	}

	// Script ada dan starter dipalsukan.
	script := filepath.Join(t.TempDir(), "chunk-panel-update")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env.server.updateScript = script
	rec = doRequest(h, http.MethodGet, "/admin/update", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Update ke v0.1.1") {
		t.Fatalf("tombol update tidak muncul setelah script terpasang: %d", rec.Code)
	}
	started := false
	env.server.startUpdate = func(gotScript, logPath string) error {
		started = true
		if gotScript != script {
			t.Errorf("script = %q, mau %q", gotScript, script)
		}
		if logPath != filepath.Join(env.server.cfg.DataDir, "update.log") {
			t.Errorf("logPath = %q", logPath)
		}
		return nil
	}
	rec = doRequest(h, http.MethodPost, "/admin/update", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/update?started=1" {
		t.Fatalf("POST update = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if !started {
		t.Fatal("starter update tidak dipanggil")
	}

	// Halaman setelah update dimulai menampilkan banner tunggu + log.
	if err := os.WriteFile(filepath.Join(env.server.cfg.DataDir, "update.log"), []byte("mulai update\nselesai\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(h, http.MethodGet, "/admin/update?started=1", nil, []*http.Cookie{adminCookie})
	body = rec.Body.String()
	for _, want := range []string{"data-update-wait", "Update sedang berjalan", "selesai", "Log Update Terakhir"} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman update started tidak memuat %q", want)
		}
	}

	// Starter error -> 500, halaman tetap tampil dengan pesan.
	env.server.startUpdate = func(string, string) error { return errors.New("gagal start") }
	rec = doRequest(h, http.MethodPost, "/admin/update", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Gagal memulai update") {
		t.Fatalf("POST update starter error = %d", rec.Code)
	}
}

func TestAdminUpdateLatestAndErrorStates(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	env.server.version = "v0.1.1"
	adminCookie := loginAs(t, h, "admin", "password123")

	env.server.checkLatest = func(context.Context) (releaseInfo, error) {
		return releaseInfo{TagName: "v0.1.1", HTMLURL: "https://example.test/releases/v0.1.1"}, nil
	}
	rec := doRequest(h, http.MethodGet, "/admin/update", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Sudah terbaru") {
		t.Fatalf("versi terbaru = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "Update ke v0.1.1") {
		t.Fatal("tombol update tidak boleh muncul jika sudah terbaru")
	}

	env.server.checkLatest = func(context.Context) (releaseInfo, error) {
		return releaseInfo{}, errors.New("GitHub tidak bisa diakses")
	}
	rec = doRequest(h, http.MethodGet, "/admin/update", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Gagal cek update") {
		t.Fatalf("error cek update = %d %s", rec.Code, rec.Body.String())
	}
}
