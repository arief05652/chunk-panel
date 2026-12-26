package web

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arief05652/chunk-panel/internal/store"
)

func TestBandwidthCounterAndAdminAlert(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	addTestSite(t, env, alice, "toko", "static")
	if err := env.files.WriteText("alice", "sites/toko/index.html", "Toko Alice", 1024); err != nil {
		t.Fatal(err)
	}

	h := env.handler
	rec := doHostRequest(h, "toko.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "Toko Alice" {
		t.Fatalf("situs toko = %d %q", rec.Code, rec.Body.String())
	}
	usage, err := env.store.ListBandwidthUsage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if usage[alice.ID].BytesOut != int64(len("Toko Alice")) || usage[alice.ID].BytesIn != 0 {
		t.Fatalf("usage setelah GET = %+v", usage[alice.ID])
	}

	// Situs PHP: body request masuk ikut dihitung.
	phpSite, err := env.store.CreateSiteWithOptions(context.Background(), alice.ID, "kalkulator", "php", "sites/kalkulator", "8.3", "php")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.files.Mkdir("alice", "sites/kalkulator"); err != nil {
		t.Fatal(err)
	}
	if err := env.files.WriteText("alice", "sites/kalkulator/index.php", "<?php echo 'ok';", 1024); err != nil {
		t.Fatal(err)
	}
	_ = phpSite
	sock := filepath.Join(t.TempDir(), "alice.sock")
	startSiteFCGI(t, sock, func(siteFCGIRequest) string {
		return "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: 2\r\n\r\nok"
	})
	env.server.phpSocket = func(string, string) string { return sock }
	form := url.Values{"angka1": {"12"}, "angka2": {"3"}}
	rec = doHostRequest(h, "kalkulator.chunk.my.id", http.MethodPost, "/", form, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("situs php = %d %q", rec.Code, rec.Body.String())
	}
	usage, _ = env.store.ListBandwidthUsage(context.Background())
	if usage[alice.ID].BytesIn != int64(len(form.Encode())) || usage[alice.ID].BytesOut != int64(len("Toko Alice")+2) {
		t.Fatalf("usage setelah POST = %+v", usage[alice.ID])
	}

	adminCookie := loginAs(t, h, "admin", "password123")
	adminCSRF := pageCSRF(t, h, "/admin/users/alice", adminCookie)
	limits := url.Values{
		"csrf_token": {adminCSRF}, "ram_mb": {"256"}, "cpu_percent": {"50"}, "disk_mb": {"1024"},
		"max_databases": {"1"}, "max_subdomains": {"5"}, "max_tasks": {"512"}, "bandwidth_limit_mb": {"1"},
	}
	rec = doRequest(h, http.MethodPost, "/admin/users/alice/limits", limits, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("simpan limit = %d %s", rec.Code, rec.Body.String())
	}
	updated, err := env.store.UserByUsername(context.Background(), "alice")
	if err != nil || updated.BandwidthLimitMB != 1 {
		t.Fatalf("limit bandwidth = %+v err=%v", updated, err)
	}
	// Di bawah limit: belum ada peringatan.
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "Lewat limit") {
		t.Fatalf("daftar user sebelum lewat limit = %d", rec.Code)
	}
	// Lewat limit: badge muncul di daftar dan detail user admin.
	if err := env.store.AddBandwidthUsage(context.Background(), alice.ID, 2<<20, 0); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Lewat limit") {
		t.Fatalf("daftar user tidak menandai lewat limit: %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users/alice", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Traffic lewat limit") {
		t.Fatalf("detail user tidak menandai lewat limit: %d", rec.Code)
	}

	// User tidak melihat pemakaian bandwidth di halaman mana pun.
	aliceCookie := loginAs(t, h, "alice", "password123")
	for _, path := range []string{"/dashboard", "/account", "/api/usage", "/sites"} {
		rec = doRequest(h, http.MethodGet, path, nil, []*http.Cookie{aliceCookie})
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
		if strings.Contains(strings.ToLower(rec.Body.String()), "bandwidth") {
			t.Fatalf("halaman user %s menampilkan bandwidth", path)
		}
	}

	// Limit 0 = tanpa batas; nilai negatif ditolak.
	if v := bandwidthViewFor(store.User{BandwidthLimitMB: 0}, store.BandwidthUsage{BytesOut: 10 << 20}); v.Over {
		t.Fatal("limit 0 tidak boleh dianggap lewat limit")
	}
	limits.Set("bandwidth_limit_mb", "-1")
	rec = doRequest(h, http.MethodPost, "/admin/users/alice/limits", limits, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Limit bandwidth") {
		t.Fatalf("limit negatif = %d", rec.Code)
	}
}
