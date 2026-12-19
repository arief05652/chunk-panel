package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/arief05652/chunk-panel/internal/system"
)

func TestRuntimeVersionSelectionAndAdminSites(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	createSiteUser(t, env, "alice")
	bob := createSiteUser(t, env, "bob")
	h := env.handler
	aliceCookie := loginAs(t, h, "alice", "password123")
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/sites", aliceCookie)

	// PHP versi eksplisit dipakai dan diteruskan ke hosting manager.
	rec := doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"php82"}, "type": {"php"}, "php_version": {"8.2"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create php 8.2 = %d %s", rec.Code, rec.Body.String())
	}
	site, err := env.store.SiteByLabel(context.Background(), "php82")
	if err != nil || site.PHPVersion != "8.2" {
		t.Fatalf("php_version tersimpan salah: %+v err=%v", site, err)
	}
	if env.hosting.phpVersions["alice"] != "8.2" {
		t.Fatalf("ApplyPHP versi = %q, mau 8.2", env.hosting.phpVersions["alice"])
	}
	// Versi di luar allowlist ditolak.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"php99"}, "type": {"php"}, "php_version": {"9.9"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Versi PHP tidak tersedia") {
		t.Fatalf("versi PHP invalid = %d %s", rec.Code, rec.Body.String())
	}
	// Form menampilkan pilihan versi dari runtime terdeteksi.
	rec = doRequest(h, http.MethodGet, "/sites", nil, []*http.Cookie{aliceCookie})
	body := rec.Body.String()
	if !strings.Contains(body, "PHP 8.3") || !strings.Contains(body, "PHP 8.2") {
		t.Fatal("form situs harus menampilkan pilihan versi PHP")
	}

	// Aplikasi Python memakai runtime+versi yang dipilih.
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"pyapp"}, "workdir": {""}, "command": {"python3 app.py"},
		"runtime": {"python"}, "runtime_version": {"3.12"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create python app = %d %s", rec.Code, rec.Body.String())
	}
	appSite, err := env.store.SiteByLabel(context.Background(), "pyapp")
	if err != nil {
		t.Fatal(err)
	}
	app, err := env.store.AppBySiteID(context.Background(), appSite.ID)
	if err != nil || app.Runtime != "python" || app.RuntimeVersion != "3.12" {
		t.Fatalf("runtime app tersimpan salah: %+v err=%v", app, err)
	}
	call := env.hosting.appsApplied["alice/pyapp"]
	if call.runtime != "python" || call.runtimeVersion != "3.12" {
		t.Fatalf("ApplyApp runtime salah: %+v", call)
	}
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"badpy"}, "command": {"python3 app.py"},
		"runtime": {"python"}, "runtime_version": {"3.99"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Versi Python tidak tersedia") {
		t.Fatalf("versi Python invalid = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/apps", nil, []*http.Cookie{aliceCookie})
	body = rec.Body.String()
	if !strings.Contains(body, "Node 22") || !strings.Contains(body, "Python 3.12") {
		t.Fatal("form aplikasi harus menampilkan pilihan versi runtime")
	}

	// Admin melihat semua domain semua user.
	env.files.Mkdir("bob", "sites")
	env.files.Mkdir("bob", "sites/blog")
	if _, err := env.store.CreateSiteWithPHP(context.Background(), bob.ID, "blog", "static", "sites/blog", ""); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(h, http.MethodGet, "/admin/sites", nil, []*http.Cookie{adminCookie})
	body = rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/sites = %d %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"php82.chunk.my.id", "pyapp.chunk.my.id", "blog.chunk.my.id", "alice", "bob", "PHP 8.2", "Python 3.12", fmt.Sprint(app.Port)} {
		if !strings.Contains(body, want) {
			t.Errorf("/admin/sites tidak memuat %q", want)
		}
	}
	rec = doRequest(h, http.MethodGet, "/admin/users/alice", nil, []*http.Cookie{adminCookie})
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "php82.chunk.my.id") || !strings.Contains(body, "pyapp.chunk.my.id") {
		t.Fatalf("detail user admin tidak menampilkan domain: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/admin", nil, []*http.Cookie{adminCookie})
	body = rec.Body.String()
	for _, want := range []string{"Total Domain", "Situs PHP", "Aplikasi", `data-usage-field="total_sites">3<`} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard admin tidak memuat %q", want)
		}
	}
	rec = doRequest(h, http.MethodGet, "/admin/sites", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user biasa GET /admin/sites = %d, mau 403", rec.Code)
	}
}

func TestAdminMaxTasksLimitAndMonitoring(t *testing.T) {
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
		"max_databases": {"1"},
		"max_tasks":     {"256"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create bob = %d %s", rec.Code, rec.Body.String())
	}
	if env.hosting.slices["bob"] != [3]int{256, 50, 256} {
		t.Fatalf("slice tasks salah: %v", env.hosting.slices)
	}
	bob, err := env.store.UserByUsername(context.Background(), "bob")
	if err != nil || bob.MaxTasks != 256 {
		t.Fatalf("max_tasks user = %+v err=%v", bob, err)
	}

	rec = doRequest(h, http.MethodPost, "/admin/users/bob/limits", url.Values{
		"csrf_token":    {csrf},
		"ram_mb":        {"512"},
		"cpu_percent":   {"100"},
		"disk_mb":       {"2048"},
		"max_databases": {"2"},
		"max_tasks":     {"128"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update limit = %d %s", rec.Code, rec.Body.String())
	}
	if env.hosting.slices["bob"] != [3]int{512, 100, 128} {
		t.Fatalf("slice tasks tidak update: %v", env.hosting.slices)
	}
	// Batas tasks di luar range ditolak.
	for _, invalid := range []string{"31", "4097"} {
		rec = doRequest(h, http.MethodPost, "/admin/users/bob/limits", url.Values{
			"csrf_token":    {csrf},
			"ram_mb":        {"512"},
			"cpu_percent":   {"100"},
			"disk_mb":       {"2048"},
			"max_databases": {"2"},
			"max_tasks":     {invalid},
		}, []*http.Cookie{adminCookie})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "maks tasks harus 32-4096") {
			t.Fatalf("max_tasks %s = %d %s", invalid, rec.Code, rec.Body.String())
		}
	}
	// Monitoring memakai limit dinamis.
	env.hosting.usage["bob"] = system.Usage{Available: true, ActiveState: "active", TasksKnown: true, Tasks: 64}
	bobCookie := loginAs(t, h, "bob", "password123")
	rec = doRequest(h, http.MethodGet, "/api/usage", nil, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"tasks_limit":128`) || !strings.Contains(rec.Body.String(), `"tasks_bar":50`) {
		t.Fatalf("API usage tasks = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-usage-field="tasks_limit">128<`) {
		t.Fatalf("dashboard tasks limit = %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users/bob", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `name="max_tasks" value="128"`) {
		t.Fatalf("form admin tasks = %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "64") || !strings.Contains(rec.Body.String(), "/ 128") {
		t.Fatalf("daftar user tidak menampilkan tasks: %d", rec.Code)
	}
}

func TestDeletePHPSiteKeepsOtherVersion(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	createSiteUser(t, env, "alice")
	h := env.handler
	cookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/sites", cookie)
	for _, tc := range []struct{ label, version string }{{"satu", "8.2"}, {"dua", "8.3"}} {
		rec := doRequest(h, http.MethodPost, "/sites", url.Values{
			"csrf_token": {csrf}, "label": {tc.label}, "type": {"php"}, "php_version": {tc.version},
		}, []*http.Cookie{cookie})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("create %s = %d %s", tc.label, rec.Code, rec.Body.String())
		}
	}
	first, err := env.store.SiteByLabel(context.Background(), "satu")
	if err != nil {
		t.Fatal(err)
	}
	rec := doRequest(h, http.MethodPost, "/sites/delete", url.Values{
		"csrf_token": {csrf}, "id": {fmt.Sprint(first.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete satu = %d", rec.Code)
	}
	if len(env.hosting.phpVersionOff) != 1 || env.hosting.phpVersionOff[0] != "alice:8.2" {
		t.Fatalf("DisablePHPVersion = %v, mau alice:8.2", env.hosting.phpVersionOff)
	}
	// Hapus versi terakhir juga.
	second, _ := env.store.SiteByLabel(context.Background(), "dua")
	rec = doRequest(h, http.MethodPost, "/sites/delete", url.Values{
		"csrf_token": {csrf}, "id": {fmt.Sprint(second.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || len(env.hosting.phpVersionOff) != 2 || env.hosting.phpVersionOff[1] != "alice:8.3" {
		t.Fatalf("disable versi terakhir = %v", env.hosting.phpVersionOff)
	}
}
