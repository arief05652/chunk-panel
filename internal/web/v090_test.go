package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/arief05652/chunk-panel/internal/system"
)

func attemptLogin(t *testing.T, h http.Handler, username, password string) (int, string) {
	t.Helper()
	rec := doRequest(h, http.MethodGet, "/login", nil, nil)
	csrfCookie := findCookie(rec.Result().Cookies(), csrfCookieName)
	csrf := extractCSRF(t, rec.Body.String())
	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {csrf},
		"username":   {username},
		"password":   {password},
	}, []*http.Cookie{csrfCookie})
	return rec.Code, rec.Body.String()
}

func TestMultiSessionUserAndAdminSessions(t *testing.T) {
	env := newTestEnv(t)
	createSiteUser(t, env, "alice")
	h := env.handler

	aliceCookie := loginAs(t, h, "alice", "password123")
	rec := doRequest(h, http.MethodGet, "/account", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Sesi Anda Saat Ini") || !strings.Contains(rec.Body.String(), "192.0.2.1") {
		t.Fatalf("akun tidak menampilkan sesi: %d", rec.Code)
	}

	// Login kedua ke akun user harus berhasil dan membuat sesi baru.
	rec = doRequest(h, http.MethodGet, "/login", nil, nil)
	loginCSRF := extractCSRF(t, rec.Body.String())
	csrfCookie := findCookie(rec.Result().Cookies(), csrfCookieName)
	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {loginCSRF},
		"username":   {"alice"},
		"password":   {"password123"},
	}, []*http.Cookie{csrfCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("login kedua user = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	aliceCookie2 := findCookie(rec.Result().Cookies(), sessionCookieName)
	if aliceCookie2 == nil {
		t.Fatal("cookie sesi user kedua tidak dibuat")
	}
	for _, cookie := range []*http.Cookie{aliceCookie, aliceCookie2} {
		rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{cookie})
		if rec.Code != http.StatusOK {
			t.Fatalf("sesi user harus tetap valid: %d", rec.Code)
		}
	}

	// Logout satu perangkat tidak mematikan sesi perangkat lain.
	csrf := pageCSRF(t, h, "/dashboard", aliceCookie)
	rec = doRequest(h, http.MethodPost, "/logout", url.Values{"csrf_token": {csrf}}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("logout = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("sesi yang logout harus tidak valid: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{aliceCookie2})
	if rec.Code != http.StatusOK {
		t.Fatalf("sesi perangkat lain harus tetap valid: %d", rec.Code)
	}

	adminCookie := loginAs(t, h, "admin", "password123")
	rec = doRequest(h, http.MethodGet, "/admin/sessions", nil, []*http.Cookie{adminCookie})
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Sesi Aktif") || !strings.Contains(body, "alice") || !strings.Contains(body, "192.0.2.1") {
		t.Fatalf("admin sessions = %d %s", rec.Code, body)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Sedang login") {
		t.Fatalf("daftar user tidak menandai sesi aktif: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users/alice", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Sesi Aktif") {
		t.Fatalf("detail user tidak menampilkan sesi: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/admin/sessions", nil, []*http.Cookie{aliceCookie2})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user biasa akses sesi admin = %d", rec.Code)
	}

	// Paksa logout menghapus semua sesi user.
	csrf = pageCSRF(t, h, "/admin/sessions", adminCookie)
	rec = doRequest(h, http.MethodPost, "/admin/sessions/logout", url.Values{
		"csrf_token": {csrf}, "username": {"alice"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/sessions?revoked=1" {
		t.Fatalf("paksa logout = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{aliceCookie2})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("sesi lama harus tidak valid: %d", rec.Code)
	}
	if code, body := attemptLogin(t, h, "alice", "password123"); code != http.StatusSeeOther {
		t.Fatalf("login setelah paksa logout = %d %s", code, body)
	}

	// Admin tetap satu sesi: login kedua menggantikan sesi admin lama.
	rec = doRequest(h, http.MethodGet, "/login", nil, nil)
	loginCSRF = extractCSRF(t, rec.Body.String())
	csrfCookie = findCookie(rec.Result().Cookies(), csrfCookieName)
	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {loginCSRF},
		"username":   {"admin"},
		"password":   {"password123"},
	}, []*http.Cookie{csrfCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("login admin kedua = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	newAdminCookie := findCookie(rec.Result().Cookies(), sessionCookieName)
	if newAdminCookie == nil {
		t.Fatal("cookie sesi admin baru tidak dibuat")
	}
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("sesi admin lama harus tidak valid: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{newAdminCookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("sesi admin baru harus valid: %d", rec.Code)
	}
}

func TestFreezeUserOnDisableAndThawOnEnable(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)
	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token": {csrf}, "username": {"alice"}, "password": {"password123"},
		"ram_mb": {"256"}, "cpu_percent": {"50"}, "disk_mb": {"1024"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create alice = %d %s", rec.Code, rec.Body.String())
	}
	aliceCookie := loginAs(t, h, "alice", "password123")
	csrf = pageCSRF(t, h, "/admin/users/alice", adminCookie)

	rec = doRequest(h, http.MethodPost, "/admin/users/alice/status", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("disable = %d %s", rec.Code, rec.Body.String())
	}
	if len(env.hosting.frozen) != 1 || env.hosting.frozen[0] != "alice" {
		t.Fatalf("freeze tidak dipanggil: %v", env.hosting.frozen)
	}
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("sesi user nonaktif masih valid: %d", rec.Code)
	}
	if code, _ := attemptLogin(t, h, "alice", "password123"); code != http.StatusUnauthorized {
		t.Fatalf("login user nonaktif = %d", code)
	}
	// Data user tetap ada.
	if _, err := env.store.UserByUsername(context.Background(), "alice"); err != nil {
		t.Fatalf("user nonaktif harus tetap tercatat: %v", err)
	}

	rec = doRequest(h, http.MethodPost, "/admin/users/alice/status", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("enable = %d %s", rec.Code, rec.Body.String())
	}
	if len(env.hosting.thawed) != 1 || env.hosting.thawed[0] != "alice" {
		t.Fatalf("thaw tidak dipanggil: %v", env.hosting.thawed)
	}
	if code, body := attemptLogin(t, h, "alice", "password123"); code != http.StatusSeeOther {
		t.Fatalf("login setelah aktif = %d %s", code, body)
	}
}

func TestAdminRuntimeManagement(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	env.hosting.toolUVVersion = "0.9.0"
	env.hosting.toolNVMVersion = "0.40.1"
	env.server.checkLatestURL = func(_ context.Context, target string) (releaseInfo, error) {
		if strings.Contains(target, "astral-sh/uv") {
			return releaseInfo{TagName: "0.9.5"}, nil
		}
		return releaseInfo{TagName: "v0.41.0"}, nil
	}
	adminCookie := loginAs(t, h, "admin", "password123")
	rec := doRequest(h, http.MethodGet, "/admin/runtimes", nil, []*http.Cookie{adminCookie})
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/runtimes = %d %s", rec.Code, body)
	}
	for _, want := range []string{"Kelola Runtime", "0.9.0", "0.9.5", "0.40.1", "v0.41.0", "Node 22", "Python 3.12", "PHP 8.3", "Update uv", "Update nvm"} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman runtime tidak memuat %q", want)
		}
	}
	csrf := extractCSRF(t, body)

	// Validasi versi.
	rec = doRequest(h, http.MethodPost, "/admin/runtimes/install", url.Values{
		"csrf_token": {csrf}, "runtime": {"python"}, "version": {"3.13;rm -rf /"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "tidak valid") {
		t.Fatalf("versi invalid = %d %s", rec.Code, rec.Body.String())
	}

	waitJob := func() {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			r := doRequest(h, http.MethodGet, "/admin/runtimes/status", nil, []*http.Cookie{adminCookie})
			var st struct {
				Running bool `json:"running"`
				Done    bool `json:"done"`
			}
			if json.Unmarshal(r.Body.Bytes(), &st) == nil && !st.Running && st.Done {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("job runtime tidak selesai")
	}

	rec = doRequest(h, http.MethodPost, "/admin/runtimes/install", url.Values{
		"csrf_token": {csrf}, "runtime": {"python"}, "version": {"3.13"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("install python = %d %s", rec.Code, rec.Body.String())
	}
	waitJob()
	if len(env.hosting.runtimeInstalls) != 1 || env.hosting.runtimeInstalls[0] != "python:3.13" {
		t.Fatalf("install runtime = %v", env.hosting.runtimeInstalls)
	}

	rec = doRequest(h, http.MethodPost, "/admin/runtimes/update", url.Values{
		"csrf_token": {csrf}, "tool": {"uv"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update uv = %d", rec.Code)
	}
	waitJob()
	if len(env.hosting.runtimeUpdates) != 1 || env.hosting.runtimeUpdates[0] != "uv" {
		t.Fatalf("update runtime tool = %v", env.hosting.runtimeUpdates)
	}

	// Guard uninstall: versi terpakai app dan versi terakhir.
	alice := createSiteUser(t, env, "alice")
	app, err := env.store.CreateAppWithRuntime(context.Background(), alice.ID, "toko", "apps/toko", "node server.js", "node", "22", 30000, 30001)
	if err != nil {
		t.Fatal(err)
	}
	_ = app
	rec = doRequest(h, http.MethodPost, "/admin/runtimes/uninstall", url.Values{
		"csrf_token": {csrf}, "runtime": {"node"}, "version": {"22"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "masih dipakai") {
		t.Fatalf("uninstall versi terpakai = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/admin/runtimes/uninstall", url.Values{
		"csrf_token": {csrf}, "runtime": {"node"}, "version": {"20"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("uninstall node 20 = %d %s", rec.Code, rec.Body.String())
	}
	waitJob()
	if len(env.hosting.runtimeUninstalls) != 1 || env.hosting.runtimeUninstalls[0] != "node:20" {
		t.Fatalf("uninstall runtime = %v", env.hosting.runtimeUninstalls)
	}
	// Hapus versi terakhir ditolak (fake hanya punya 20,22; setelah 20 dihapus fake tetap 2, jadi cek Python).
	env.hosting.runtimeVersions = system.RuntimeVersions{
		PHP: []string{"8.3", "8.2"}, Node: []string{"22"}, Python: []string{"3.12"},
	}
	rec = doRequest(h, http.MethodPost, "/admin/runtimes/uninstall", url.Values{
		"csrf_token": {csrf}, "runtime": {"python"}, "version": {"3.12"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Minimal satu versi") {
		t.Fatalf("uninstall versi terakhir = %d %s", rec.Code, rec.Body.String())
	}
	aliceCookie := loginAs(t, h, "alice", "password123")
	rec = doRequest(h, http.MethodGet, "/admin/runtimes", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user biasa akses runtime = %d", rec.Code)
	}
}
