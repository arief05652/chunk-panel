package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/arief05652/chunk-panel/internal/store"
)

func TestRenameSiteAndApp(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	if err := env.store.UpdateLimits(context.Background(), "alice", 256, 50, 1024, 1, 2, 512, 0); err != nil {
		t.Fatal(err)
	}
	toko := addTestSite(t, env, alice, "toko", "static")
	blog, err := env.store.CreateSiteWithOptions(context.Background(), alice.ID, "blog", "php", "sites/blog/public", "8.3", "laravel")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"sites", "sites/blog", "sites/blog/public"} {
		if err := env.files.Mkdir("alice", dir); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
	}
	if err := env.files.CreateFile("alice", "sites/toko/index.html", 1024); err != nil {
		t.Fatal(err)
	}

	h := env.handler
	cookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/sites", cookie)

	// Rename situs static; kuota subdomain tidak dihitung ulang (2 situs, maks 2).
	rec := doRequest(h, http.MethodPost, "/sites/rename", url.Values{"csrf_token": {csrf}, "id": {itoa(toko.ID)}, "label": {"toko-baru"}}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/sites?renamed=1" {
		t.Fatalf("rename site = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	renamed, err := env.store.SiteByLabel(context.Background(), "toko-baru")
	if err != nil || renamed.DocRoot != "sites/toko-baru" {
		t.Fatalf("site baru = %+v err=%v", renamed, err)
	}
	if _, err := env.store.SiteByLabel(context.Background(), "toko"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("label lama masih ada: %v", err)
	}
	if _, err := env.files.Stat("alice", "sites/toko-baru/index.html"); err != nil {
		t.Fatalf("file tidak ikut pindah: %v", err)
	}
	if _, err := env.files.Stat("alice", "sites/toko"); !os.IsNotExist(err) {
		t.Fatalf("folder lama masih ada: %v", err)
	}

	// Rename situs PHP dengan docroot subfolder.
	rec = doRequest(h, http.MethodPost, "/sites/rename", url.Values{"csrf_token": {csrf}, "id": {itoa(blog.ID)}, "label": {"artikel"}}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("rename php = %d %s", rec.Code, rec.Body.String())
	}
	renamedPHP, err := env.store.SiteByLabel(context.Background(), "artikel")
	if err != nil || renamedPHP.DocRoot != "sites/artikel/public" {
		t.Fatalf("docroot php = %+v err=%v", renamedPHP, err)
	}
	if _, err := env.files.Stat("alice", "sites/artikel/public"); err != nil {
		t.Fatalf("docroot baru tidak ada: %v", err)
	}

	// Validasi: bentrok, reserved, sama, DNS.
	for _, tc := range []struct {
		label string
		want  string
	}{
		{"artikel", "sudah dipakai"},
		{"panel", "reserved"},
		{"toko-baru", "sama"},
	} {
		rec = doRequest(h, http.MethodPost, "/sites/rename", url.Values{"csrf_token": {csrf}, "id": {itoa(toko.ID)}, "label": {tc.label}}, []*http.Cookie{cookie})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("rename %q = %d, mau error %q", tc.label, rec.Code, tc.want)
		}
	}
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return true, nil }
	rec = doRequest(h, http.MethodPost, "/sites/rename", url.Values{"csrf_token": {csrf}, "id": {itoa(toko.ID)}, "label": {"dnsdipakai"}}, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "record DNS") {
		t.Fatalf("rename DNS bentrok = %d %s", rec.Code, rec.Body.String())
	}
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }

	// Rename aplikasi: folder, workdir, unit lama mati, unit baru jalan.
	if err := env.store.UpdateLimits(context.Background(), "alice", 256, 50, 1024, 1, 3, 512, 0); err != nil {
		t.Fatal(err)
	}
	appCSRF := pageCSRF(t, h, "/apps", cookie)
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {appCSRF}, "label": {"backend"}, "command": {"node server.js"},
		"runtime": {"node"}, "runtime_version": {"22"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("buat app = %d %s", rec.Code, rec.Body.String())
	}
	apps, err := env.store.ListAppsByUser(context.Background(), alice.ID)
	if err != nil || len(apps) != 1 {
		t.Fatalf("list app = %v err=%v", apps, err)
	}
	app := apps[0]
	if _, err := env.files.Stat("alice", "apps/backend"); err != nil {
		t.Fatalf("folder app tidak ada: %v", err)
	}
	rec = doRequest(h, http.MethodPost, "/apps/rename", url.Values{"csrf_token": {appCSRF}, "id": {itoa(app.ID)}, "label": {"layanan"}}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/apps?renamed=1" {
		t.Fatalf("rename app = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	moved, err := env.store.AppByID(context.Background(), app.ID)
	if err != nil || moved.Label != "layanan" || moved.Workdir != "apps/layanan" {
		t.Fatalf("app baru = %+v err=%v", moved, err)
	}
	if _, err := env.files.Stat("alice", "apps/layanan"); err != nil {
		t.Fatalf("folder app baru tidak ada: %v", err)
	}
	actions := strings.Join(env.hosting.appActions, ",")
	if !strings.Contains(actions, "disable:alice/backend") || !strings.Contains(actions, "start:alice/layanan") {
		t.Fatalf("aksi app = %s", actions)
	}
	if refreshed := strings.Join(env.hosting.appRefreshed, ","); !strings.Contains(refreshed, "alice/layanan") {
		t.Fatalf("RefreshApp app baru tidak dipanggil: %s", refreshed)
	}
}

func TestRenameSiteOwnershipAndAdmin(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	bob := createSiteUser(t, env, "bob")
	bobSite := addTestSite(t, env, bob, "punyabob", "static")
	aliceSite := addTestSite(t, env, alice, "punyaalice", "static")
	h := env.handler

	aliceCookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/sites", aliceCookie)
	rec := doRequest(h, http.MethodPost, "/sites/rename", url.Values{"csrf_token": {csrf}, "id": {itoa(bobSite.ID)}, "label": {"diambil"}}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("rename situs orang lain = %d", rec.Code)
	}

	adminCookie := loginAs(t, h, "admin", "password123")
	adminCSRF := pageCSRF(t, h, "/admin/users/alice", adminCookie)
	rec = doRequest(h, http.MethodPost, "/admin/users/alice/sites/rename", url.Values{"csrf_token": {adminCSRF}, "id": {itoa(aliceSite.ID)}, "label": {"kelolaanadmin"}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/users/alice" {
		t.Fatalf("rename admin = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if _, err := env.store.SiteByLabel(context.Background(), "kelolaanadmin"); err != nil {
		t.Fatalf("label baru tidak tersimpan: %v", err)
	}
	// Admin tidak boleh memakai route user.
	rec = doRequest(h, http.MethodPost, "/sites/rename", url.Values{"csrf_token": {adminCSRF}, "id": {itoa(aliceSite.ID)}, "label": {"dariadmin"}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin ke route user = %d", rec.Code)
	}
}
