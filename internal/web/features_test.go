package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arief05652/chunk-panel/internal/store"
)

func TestAdminBlockedFromHostingFeatures(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)

	for _, path := range []string{"/sites", "/apps", "/files", "/databases", "/account"} {
		rec := doRequest(h, http.MethodGet, path, nil, []*http.Cookie{adminCookie})
		if rec.Code != http.StatusForbidden {
			t.Errorf("GET %s sebagai admin = %d, mau 403", path, rec.Code)
		}
	}
	rec := doRequest(h, http.MethodGet, "/api/usage", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("GET /api/usage sebagai admin = %d, mau 403", rec.Code)
	}
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{"csrf_token": {csrf}, "label": {"blog"}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /sites sebagai admin = %d, mau 403", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/users" {
		t.Fatalf("dashboard admin = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(h, http.MethodGet, "/admin", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Ringkasan Resource Semua User") {
		t.Fatalf("/admin = %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{adminCookie})
	body := rec.Body.String()
	if strings.Contains(body, `href="/files"`) || strings.Contains(body, `href="/sites"`) || strings.Contains(body, `href="/databases"`) {
		t.Fatal("sidebar admin tidak boleh memuat menu hosting")
	}
	if !strings.Contains(body, "Kelola User") || !strings.Contains(body, "Update Panel") {
		t.Fatal("sidebar admin harus memuat menu manajemen")
	}
}

func TestSubdomainCheckEndpoint(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(_ context.Context, _, label string) (bool, error) {
		return label == "dns", nil
	}
	alice := createSiteUser(t, env, "alice")
	addTestSite(t, env, alice, "blog", "static")
	createSiteUser(t, env, "bob")
	h := env.handler
	bobCookie := loginAs(t, h, "bob", "password123")

	check := func(query string) (int, subdomainCheckResponse, string) {
		rec := doRequest(h, http.MethodGet, "/api/subdomain/check?"+query, nil, []*http.Cookie{bobCookie})
		var out subdomainCheckResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String()
	}

	code, out, raw := check("label=blog&kind=site")
	if code != http.StatusOK || out.Available || out.Reason != "taken" || out.Message != "Subdomain sudah dipakai." {
		t.Fatalf("cek blog = %d %+v", code, out)
	}
	if strings.Contains(raw, "alice") {
		t.Fatal("endpoint tidak boleh membocorkan pemilik subdomain")
	}
	code, out, _ = check("label=blog&kind=app")
	if code != http.StatusOK || out.Available || out.Reason != "taken" {
		t.Fatalf("cek blog app = %d %+v", code, out)
	}
	code, out, _ = check("label=db&kind=site")
	if code != http.StatusOK || out.Available || out.Reason != "reserved" {
		t.Fatalf("cek reserved = %d %+v", code, out)
	}
	code, out, _ = check("label=ab&kind=site")
	if code != http.StatusOK || out.Available || out.Reason != "invalid" {
		t.Fatalf("cek invalid = %d %+v", code, out)
	}
	code, out, _ = check("label=dns&kind=site")
	if code != http.StatusOK || out.Available || out.Reason != "dns" {
		t.Fatalf("cek DNS = %d %+v", code, out)
	}
	code, out, _ = check("label=baru&kind=app")
	if code != http.StatusOK || !out.Available || out.Reason != "available" {
		t.Fatalf("cek tersedia = %d %+v", code, out)
	}
	code, _, _ = check("label=baru&kind=lain")
	if code != http.StatusBadRequest {
		t.Fatalf("kind invalid = %d", code)
	}

	csrf := pageCSRF(t, h, "/sites", bobCookie)
	rec := doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf},
		"label":      {"blog"},
		"type":       {"static"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Subdomain sudah dipakai.") {
		t.Fatalf("server-side conflict = %d", rec.Code)
	}
}

func exchangeSSO(env testEnv, token, secret string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/sso/exchange", strings.NewReader(url.Values{"token": {token}}.Encode()))
	req.Host = "panel.chunk.my.id"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if secret != "" {
		req.Header.Set("X-Panel-SSO", secret)
	}
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	return rec
}

func TestDatabaseLifecycleQuotaAndSSO(t *testing.T) {
	env := newTestEnv(t)
	createSiteUser(t, env, "alice")
	h := env.handler
	aliceCookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/databases", aliceCookie)

	rec := doRequest(h, http.MethodGet, "/databases", nil, []*http.Cookie{aliceCookie})
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "cp_alice") || !strings.Contains(body, "0 / 1") {
		t.Fatalf("GET /databases = %d", rec.Code)
	}
	firstPassword := env.hosting.dbUsers["alice"]
	if firstPassword == "" || !strings.Contains(body, firstPassword) {
		t.Fatal("akun database dan password harus disiapkan")
	}

	rec = doRequest(h, http.MethodPost, "/databases", url.Values{
		"csrf_token": {csrf},
		"label":      {"toko"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/databases?created=1" {
		t.Fatalf("buat database = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	alice, _ := env.store.UserByUsername(context.Background(), "alice")
	dbs, err := env.store.ListDatabasesByUser(context.Background(), alice.ID)
	if err != nil || len(dbs) != 1 || dbs[0].DBName != "cp_alice_toko" {
		t.Fatalf("database store salah: %+v err=%v", dbs, err)
	}
	if len(env.hosting.databases) != 1 || env.hosting.databases[0] != "alice/toko" {
		t.Fatalf("database MariaDB tidak dibuat: %v", env.hosting.databases)
	}

	rec = doRequest(h, http.MethodPost, "/databases", url.Values{
		"csrf_token": {csrf},
		"label":      {"kedua"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Kuota database sudah penuh") {
		t.Fatalf("kuota database tidak ditegakkan: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodPost, "/databases", url.Values{
		"csrf_token": {csrf},
		"label":      {"Bad-Label"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("label database invalid = %d", rec.Code)
	}

	rec = doRequest(h, http.MethodPost, "/databases/password", url.Values{"csrf_token": {csrf}}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reset password database = %d", rec.Code)
	}
	newPassword := env.hosting.dbUsers["alice"]
	if newPassword == "" || newPassword == firstPassword {
		t.Fatal("password database tidak berubah")
	}
	rec = doRequest(h, http.MethodGet, "/databases", nil, []*http.Cookie{aliceCookie})
	if !strings.Contains(rec.Body.String(), newPassword) || !strings.Contains(rec.Body.String(), "cp_alice_toko") {
		t.Fatal("halaman database tidak menampilkan password/nama database baru")
	}

	rec = doRequest(h, http.MethodPost, "/databases/phpmyadmin", url.Values{"csrf_token": {csrf}}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("buka phpMyAdmin = %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "https://db.chunk.my.id/chunk-signon.php?token=") {
		t.Fatalf("redirect phpMyAdmin salah: %q", location)
	}
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	token := parsed.Query().Get("token")
	if token == "" {
		t.Fatal("token SSO kosong")
	}

	if rec = exchangeSSO(env, token, "salah"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("SSO secret salah = %d", rec.Code)
	}
	rec = exchangeSSO(env, token, env.server.ssoSecret)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange SSO = %d %s", rec.Code, rec.Body.String())
	}
	var creds struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	if creds.Username != "cp_alice" || creds.Password != newPassword {
		t.Fatalf("kredensial SSO salah: %+v", creds)
	}
	if rec = exchangeSSO(env, token, env.server.ssoSecret); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token SSO harus sekali pakai, dapat %d", rec.Code)
	}

	// Token kedaluwarsa.
	rec = doRequest(h, http.MethodPost, "/databases/phpmyadmin", url.Values{"csrf_token": {csrf}}, []*http.Cookie{aliceCookie})
	expiredToken := ""
	if parsed, err = url.Parse(rec.Header().Get("Location")); err == nil {
		expiredToken = parsed.Query().Get("token")
	}
	env.server.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if rec = exchangeSSO(env, expiredToken, env.server.ssoSecret); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token kedaluwarsa harus ditolak, dapat %d", rec.Code)
	}
	env.server.now = time.Now

	// Hapus database.
	rec = doRequest(h, http.MethodPost, "/databases/delete", url.Values{
		"csrf_token": {csrf},
		"id":         {strconv.FormatInt(dbs[0].ID, 10)},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/databases?deleted=1" {
		t.Fatalf("hapus database = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(env.hosting.dropped) != 1 || env.hosting.dropped[0] != "alice/toko" {
		t.Fatalf("database MariaDB tidak dihapus: %v", env.hosting.dropped)
	}
	if count, _ := env.store.CountDatabasesByUser(context.Background(), alice.ID); count != 0 {
		t.Fatalf("record database masih ada: %d", count)
	}

	// User disabled ditolak saat exchange.
	rec = doRequest(h, http.MethodPost, "/databases/phpmyadmin", url.Values{"csrf_token": {csrf}}, []*http.Cookie{aliceCookie})
	disabledToken := ""
	if parsed, err = url.Parse(rec.Header().Get("Location")); err == nil {
		disabledToken = parsed.Query().Get("token")
	}
	if err := env.store.SetDisabled(context.Background(), "alice", true); err != nil {
		t.Fatal(err)
	}
	if rec = exchangeSSO(env, disabledToken, env.server.ssoSecret); rec.Code != http.StatusUnauthorized {
		t.Fatalf("SSO user disabled = %d, mau 401", rec.Code)
	}
}

func TestDiskUsageIncludesDatabaseUsage(t *testing.T) {
	env := newTestEnv(t)
	createSiteUser(t, env, "alice")
	if err := env.files.WriteText("alice", "a.txt", "x", 1024); err != nil {
		t.Fatal(err)
	}
	env.hosting.databaseUsage = map[string]int64{"alice": 2 << 20}
	cookie := loginAs(t, env.handler, "alice", "password123")
	rec := doRequest(env.handler, http.MethodGet, "/api/usage", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/usage = %d %s", rec.Code, rec.Body.String())
	}
	var view usageView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.DiskDisplay != "2.0 MB" {
		t.Fatalf("disk display = %q, mau 2.0 MB (file + database)", view.DiskDisplay)
	}
	rec = doRequest(env.handler, http.MethodGet, "/files", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "2.0 MB") {
		t.Fatalf("file manager tidak menampilkan usage database: %d", rec.Code)
	}
}

func TestAdminMaxDatabases(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)

	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":    {csrf},
		"username":      {"bob"},
		"password":      {"password123"},
		"ram_mb":        {"256"},
		"cpu_percent":   {"50"},
		"disk_mb":       {"1024"},
		"max_databases": {"3"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("buat bob = %d %s", rec.Code, rec.Body.String())
	}
	bob, _ := env.store.UserByUsername(context.Background(), "bob")
	if bob.MaxDatabases != 3 {
		t.Fatalf("max database user = %d, mau 3", bob.MaxDatabases)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users/bob", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Maks Database") || !strings.Contains(rec.Body.String(), "0 / 3") {
		t.Fatalf("detail user tidak menampilkan kuota database: %d", rec.Code)
	}

	rec = doRequest(h, http.MethodPost, "/admin/users/bob/limits", url.Values{
		"csrf_token":    {csrf},
		"ram_mb":        {"256"},
		"cpu_percent":   {"50"},
		"disk_mb":       {"1024"},
		"max_databases": {"51"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("max database 51 harus ditolak: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodPost, "/admin/users/bob/limits", url.Values{
		"csrf_token":    {csrf},
		"ram_mb":        {"256"},
		"cpu_percent":   {"50"},
		"disk_mb":       {"1024"},
		"max_databases": {"0"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update max database = %d", rec.Code)
	}
	bob, _ = env.store.UserByUsername(context.Background(), "bob")
	if bob.MaxDatabases != 0 {
		t.Fatalf("max database tidak update: %d", bob.MaxDatabases)
	}
	bobCookie := loginAs(t, h, "bob", "password123")
	bobCSRF := pageCSRF(t, h, "/databases", bobCookie)
	rec = doRequest(h, http.MethodPost, "/databases", url.Values{
		"csrf_token": {bobCSRF},
		"label":      {"toko"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Kuota database sudah penuh") {
		t.Fatalf("user dengan kuota 0 bisa buat database: %d", rec.Code)
	}
}

func TestAdminMaxSubdomains(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	adminCSRF := pageCSRF(t, h, "/admin/users", adminCookie)

	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":     {adminCSRF},
		"username":       {"bob"},
		"password":       {"password123"},
		"ram_mb":         {"256"},
		"cpu_percent":    {"50"},
		"disk_mb":        {"1024"},
		"max_databases":  {"1"},
		"max_subdomains": {"2"},
		"max_tasks":      {"512"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("buat bob = %d %s", rec.Code, rec.Body.String())
	}
	bob, _ := env.store.UserByUsername(context.Background(), "bob")
	if bob.MaxSubdomains != 2 {
		t.Fatalf("max subdomain user = %d, mau 2", bob.MaxSubdomains)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users/bob", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Maks Subdomain") || !strings.Contains(rec.Body.String(), "0 / 2") {
		t.Fatalf("detail user tidak menampilkan kuota subdomain: %d", rec.Code)
	}

	limits := func(maxSub string) *httptest.ResponseRecorder {
		return doRequest(h, http.MethodPost, "/admin/users/bob/limits", url.Values{
			"csrf_token":     {adminCSRF},
			"ram_mb":         {"256"},
			"cpu_percent":    {"50"},
			"disk_mb":        {"1024"},
			"max_databases":  {"1"},
			"max_subdomains": {maxSub},
			"max_tasks":      {"512"},
		}, []*http.Cookie{adminCookie})
	}
	rec = limits("51")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "maks subdomain harus 0-50") {
		t.Fatalf("max subdomain 51 harus ditolak: %d %s", rec.Code, rec.Body.String())
	}

	bobCookie := loginAs(t, h, "bob", "password123")
	bobCSRF := pageCSRF(t, h, "/sites", bobCookie)
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {bobCSRF}, "label": {"blog"}, "type": {"static"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("buat situs pertama = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {bobCSRF}, "label": {"toko"}, "command": {"node server.js"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("buat app pertama = %d %s", rec.Code, rec.Body.String())
	}
	// Situs dan aplikasi dihitung gabungan.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {bobCSRF}, "label": {"tiga"}, "type": {"static"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Kuota subdomain sudah penuh") {
		t.Fatalf("situs di atas kuota harus ditolak: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {bobCSRF}, "label": {"empat"}, "command": {"node server.js"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Kuota subdomain sudah penuh") {
		t.Fatalf("app di atas kuota harus ditolak: %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/sites", nil, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Subdomain 2 / 2") {
		t.Fatalf("halaman situs tidak menampilkan pemakaian subdomain: %d", rec.Code)
	}

	// Menurunkan batas tidak menghapus subdomain lama.
	rec = limits("0")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("turunkan max subdomain = %d %s", rec.Code, rec.Body.String())
	}
	bob, _ = env.store.UserByUsername(context.Background(), "bob")
	if bob.MaxSubdomains != 0 {
		t.Fatalf("max subdomain tidak update: %d", bob.MaxSubdomains)
	}
	sites, err := env.store.ListSitesByUser(context.Background(), bob.ID)
	if err != nil || len(sites) != 2 {
		t.Fatalf("subdomain lama harus tetap ada: len=%d err=%v", len(sites), err)
	}
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {bobCSRF}, "label": {"tiga"}, "type": {"static"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Kuota subdomain sudah penuh") {
		t.Fatalf("kuota 0 harus memblokir situs: %d %s", rec.Code, rec.Body.String())
	}
	rec = limits("3")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("naikkan max subdomain = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {bobCSRF}, "label": {"tiga"}, "type": {"static"},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("situs setelah kuota dinaikkan = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/account", nil, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Maks Subdomain") || !strings.Contains(rec.Body.String(), ">3<") {
		t.Fatalf("akun user tidak menampilkan batas subdomain: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "3 / 3") {
		t.Fatalf("daftar user tidak menampilkan pemakaian subdomain: %d", rec.Code)
	}
}

func TestPHPMYAdminHostRouting(t *testing.T) {
	env := newTestEnv(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "style.css"), []byte("body{color:red}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.php"), []byte("<?php echo 'pma';"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.server.phpMyAdminRoot = root
	env.server.phpMyAdminSocket = filepath.Join(t.TempDir(), "pma.sock")
	startSiteFCGI(t, env.server.phpMyAdminSocket, func(req siteFCGIRequest) string {
		if !strings.HasSuffix(req.params["SCRIPT_FILENAME"], "index.php") || req.params["SCRIPT_NAME"] != "/index.php" {
			return "Status: 500 Internal Server Error\r\n\r\nbad script"
		}
		return "Content-Type: text/html\r\n\r\nPMA OK"
	})
	h := env.handler

	rec := doHostRequest(h, "db.chunk.my.id", http.MethodGet, "/style.css", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "body{color:red}" {
		t.Fatalf("static phpMyAdmin = %d %q", rec.Code, rec.Body.String())
	}
	rec = doHostRequest(h, "db.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "PMA OK") {
		t.Fatalf("php phpMyAdmin = %d %q", rec.Code, rec.Body.String())
	}
	rec = doHostRequest(h, "db.chunk.my.id", http.MethodGet, "/tidak-ada.php", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("file tidak ada = %d", rec.Code)
	}
}

func TestStoreDatabaseUniqueness(t *testing.T) {
	env := newTestEnv(t)
	alice := createSiteUser(t, env, "alice")
	ctx := context.Background()
	if _, err := env.store.CreateDatabase(ctx, alice.ID, "toko", "cp_alice_toko"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.CreateDatabase(ctx, alice.ID, "toko", "cp_alice_toko"); err != store.ErrConflict {
		t.Fatalf("duplikat database harus ErrConflict: %v", err)
	}
}
