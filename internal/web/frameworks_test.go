package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitSiteJob(t *testing.T, h http.Handler, id string, cookie *http.Cookie) appDepsView {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rec := doRequest(h, http.MethodGet, "/sites/jobs/status?id="+id, nil, []*http.Cookie{cookie})
		if rec.Code == http.StatusOK {
			var view appDepsView
			if json.Unmarshal(rec.Body.Bytes(), &view) == nil && !view.Running && view.Done {
				return view
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job situs tidak selesai")
	return appDepsView{}
}

func TestSiteFrameworksCustomDocrootAndRouting(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	sockDir := t.TempDir()
	env.server.phpSocket = func(username, version string) string {
		return filepath.Join(sockDir, username+"-"+version+".sock")
	}
	createSiteUser(t, env, "alice")
	h := env.handler
	cookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/sites", cookie)

	// Laravel: docroot public dan folder base terpisah.
	rec := doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"laravel"}, "framework": {"laravel"}, "php_version": {"8.3"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create laravel = %d %s", rec.Code, rec.Body.String())
	}
	site, err := env.store.SiteByLabel(context.Background(), "laravel")
	if err != nil || site.Type != "php" || site.Framework != "laravel" || site.DocRoot != "sites/laravel/public" || site.PHPVersion != "8.3" {
		t.Fatalf("site laravel salah: %+v err=%v", site, err)
	}
	for _, p := range []string{"sites/laravel", "sites/laravel/public"} {
		if fi, err := env.files.Stat("alice", p); err != nil || !fi.IsDir() {
			t.Fatalf("folder %s tidak dibuat: %v", p, err)
		}
	}

	// Routing Laravel: fallback public/index.php, asset static, .env di luar docroot tidak bocor.
	for file, content := range map[string]string{
		"sites/laravel/public/index.php": "<?php echo 'laravel';",
		"sites/laravel/public/app.css":   "body{}",
		"sites/laravel/.env":             "APP_KEY=rahasia",
	} {
		if err := env.files.WriteText("alice", file, content, 1024); err != nil {
			t.Fatal(err)
		}
	}
	respond := func(req siteFCGIRequest) string {
		return "Status: 200 OK\r\nContent-Type: text/plain\r\n\r\nscript=" + req.params["SCRIPT_FILENAME"] + " doc=" + req.params["DOCUMENT_ROOT"] + " uri=" + req.params["REQUEST_URI"]
	}
	startSiteFCGI(t, filepath.Join(sockDir, "alice-8.3.sock"), respond)
	rec = doHostRequest(h, "laravel.chunk.my.id", http.MethodGet, "/dashboard?x=1", nil, nil)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, filepath.Join(env.server.cfg.HostingRoot, "alice", "sites", "laravel", "public", "index.php")) || !strings.Contains(body, "uri=/dashboard?x=1") {
		t.Fatalf("fallback laravel = %d %s", rec.Code, body)
	}
	rec = doHostRequest(h, "laravel.chunk.my.id", http.MethodGet, "/app.css", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "body{}" {
		t.Fatalf("asset laravel = %d %q", rec.Code, rec.Body.String())
	}
	for _, target := range []string{"/.env", "/vendor/autoload.php", "/composer.json"} {
		rec = doHostRequest(h, "laravel.chunk.my.id", http.MethodGet, target, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("path sensitif %s = %d, mau 404", target, rec.Code)
		}
	}

	// Custom docroot valid dan invalid.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"custom"}, "framework": {"custom"}, "docroot": {"public_html"}, "php_version": {"8.3"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create custom = %d %s", rec.Code, rec.Body.String())
	}
	custom, err := env.store.SiteByLabel(context.Background(), "custom")
	if err != nil || custom.Framework != "custom" || custom.DocRoot != "sites/custom/public_html" {
		t.Fatalf("site custom salah: %+v err=%v", custom, err)
	}
	if fi, err := env.files.Stat("alice", "sites/custom/public_html"); err != nil || !fi.IsDir() {
		t.Fatalf("docroot custom tidak dibuat: %v", err)
	}
	for _, bad := range []string{"../etc", "/etc", "a/../b", ".hidden"} {
		rec = doRequest(h, http.MethodPost, "/sites", url.Values{
			"csrf_token": {csrf}, "label": {"badcustom"}, "framework": {"custom"}, "docroot": {bad}, "php_version": {"8.3"},
		}, []*http.Cookie{cookie})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Document root custom tidak valid") {
			t.Fatalf("docroot invalid %q = %d %s", bad, rec.Code, rec.Body.String())
		}
	}

	// CodeIgniter 3: root docroot dan folder internal diblokir.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"ci3"}, "framework": {"codeigniter3"}, "php_version": {"8.3"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create ci3 = %d %s", rec.Code, rec.Body.String())
	}
	if err := env.files.WriteText("alice", "sites/ci3/index.php", "<?php echo 'ci3';", 1024); err != nil {
		t.Fatal(err)
	}
	if err := env.files.Mkdir("alice", "sites/ci3/application"); err != nil {
		t.Fatal(err)
	}
	if err := env.files.WriteText("alice", "sites/ci3/application/database.php", "<?php return [];", 1024); err != nil {
		t.Fatal(err)
	}
	rec = doHostRequest(h, "ci3.chunk.my.id", http.MethodGet, "/application/database.php", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("CI3 application harus 404: %d %s", rec.Code, rec.Body.String())
	}
	rec = doHostRequest(h, "ci3.chunk.my.id", http.MethodGet, "/welcome/index", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sites/ci3/index.php") {
		t.Fatalf("fallback CI3 = %d %s", rec.Code, rec.Body.String())
	}

	// Hapus situs Laravel menghapus folder base (termasuk .env di luar public).
	rec = doRequest(h, http.MethodPost, "/sites/delete", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete laravel = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := env.files.Stat("alice", "sites/laravel"); err == nil {
		t.Fatal("folder base laravel harus ikut terhapus")
	}
	if len(env.hosting.siteRemoved) == 0 || env.hosting.siteRemoved[0] != "alice:laravel" {
		t.Fatalf("RemoveSiteServices tidak dipanggil: %v", env.hosting.siteRemoved)
	}
}

func TestSiteStopCancelsJobAndRejectsLongRunningCommand(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	ctx := context.Background()
	site, err := env.store.CreateSiteWithOptions(ctx, alice.ID, "blog", "php", "sites/blog/public", "8.3", "laravel")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.files.Mkdir("alice", "sites"); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	if err := env.files.Mkdir("alice", "sites/blog"); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	h := env.handler
	cookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/sites", cookie)

	rec := doRequest(h, http.MethodPost, "/sites/action", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"command"}, "command": {"php artisan serve"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Jangan jalankan php artisan serve") {
		t.Fatalf("artisan serve harus ditolak = %d %s", rec.Code, rec.Body.String())
	}

	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	env.hosting.siteActionBlock = gate
	env.hosting.siteActionStarted = started
	rec = doRequest(h, http.MethodPost, "/sites/action", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"command"}, "command": {"php artisan migrate --force"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("mulai job blocking = %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("job blocking tidak mulai")
	}
	rec = doRequest(h, http.MethodPost, "/sites/control", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"stop"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "control=stopped") {
		t.Fatalf("stop saat job jalan = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	env.hosting.siteActionBlock = nil
	rec = doRequest(h, http.MethodPost, "/sites/action", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"artisan"}, "artisan_action": {"migrate"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "job=started") {
		t.Fatalf("job baru setelah stop harus mulai = %d %s", rec.Code, rec.Body.String())
	}
	close(gate)
}

func TestSiteActionsServicesAndLogs(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	createSiteUser(t, env, "alice")
	h := env.handler
	cookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/sites", cookie)

	rec := doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"blog"}, "framework": {"laravel"}, "php_version": {"8.3"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create laravel = %d %s", rec.Code, rec.Body.String())
	}
	site, err := env.store.SiteByLabel(context.Background(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	rec = doRequest(h, http.MethodGet, "/sites/detail?id="+itoa(site.ID), nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Composer Install") || !strings.Contains(rec.Body.String(), "Key Generate") {
		t.Fatalf("detail situs = %d %s", rec.Code, rec.Body.String())
	}

	for _, tc := range []struct {
		form   url.Values
		check  func() bool
		expect string
	}{
		{
			url.Values{"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"composer"}},
			func() bool {
				return len(env.hosting.siteDepsInstalled) == 1 && env.hosting.siteDepsInstalled[0] == "alice:blog:8.3"
			},
			"composer ok",
		},
		{
			url.Values{"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"prepare"}},
			func() bool {
				return len(env.hosting.sitePrepared) == 1 && env.hosting.sitePrepared[0] == "alice:blog:laravel"
			},
			"prepare ok",
		},
		{
			url.Values{"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"artisan"}, "artisan_action": {"migrate"}},
			func() bool {
				return len(env.hosting.siteCommands) == 1 && strings.Contains(env.hosting.siteCommands[0], "php artisan migrate --force")
			},
			"ok",
		},
		{
			url.Values{"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"command"}, "command": {"php artisan route:list"}},
			func() bool {
				return len(env.hosting.siteCommands) == 2 && strings.Contains(env.hosting.siteCommands[1], "php artisan route:list")
			},
			"ok",
		},
	} {
		rec = doRequest(h, http.MethodPost, "/sites/action", tc.form, []*http.Cookie{cookie})
		if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/sites/detail?id=") {
			t.Fatalf("POST action = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
		}
		view := waitSiteJob(t, h, itoa(site.ID), cookie)
		if view.Error != "" || view.Message != "Selesai." || !strings.Contains(view.Log, tc.expect) {
			t.Fatalf("job action salah: %+v", view)
		}
		if !tc.check() {
			t.Fatalf("aksi tidak tercatat: deps=%v prepared=%v commands=%v", env.hosting.siteDepsInstalled, env.hosting.sitePrepared, env.hosting.siteCommands)
		}
	}

	// Toggle queue lalu scheduler.
	rec = doRequest(h, http.MethodPost, "/sites/services", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "service": {"queue"}, "enabled": {"1"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("enable queue = %d %s", rec.Code, rec.Body.String())
	}
	site, _ = env.store.SiteByLabel(context.Background(), "blog")
	if !site.QueueEnabled || site.SchedulerEnabled {
		t.Fatalf("status layanan salah: %+v", site)
	}
	rec = doRequest(h, http.MethodPost, "/sites/services", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "service": {"scheduler"}, "enabled": {"1"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("enable scheduler = %d %s", rec.Code, rec.Body.String())
	}
	site, _ = env.store.SiteByLabel(context.Background(), "blog")
	if !site.QueueEnabled || !site.SchedulerEnabled {
		t.Fatalf("status scheduler salah: %+v", site)
	}
	if len(env.hosting.siteServices) != 2 || !strings.Contains(env.hosting.siteServices[1], "true:true") {
		t.Fatalf("ApplySiteServices salah: %v", env.hosting.siteServices)
	}
	env.hosting.siteLogs = map[string]string{"alice/blog/queue": "queue log line"}
	rec = doRequest(h, http.MethodGet, "/sites/detail?id="+itoa(site.ID)+"&log=queue", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "queue log line") {
		t.Fatalf("log queue = %d %s", rec.Code, rec.Body.String())
	}

	// Kontrol layanan PHP-FPM dan log situs.
	env.hosting.sitePHPLog = "php-fpm log line"
	if err := env.files.Mkdir("alice", "sites/blog/storage"); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	if err := env.files.Mkdir("alice", "sites/blog/storage/logs"); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	if err := env.files.WriteText("alice", "sites/blog/storage/logs/laravel.log", "[2026] laravel log line\n", 1); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(h, http.MethodGet, "/sites/detail?id="+itoa(site.ID), nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Kontrol Situs") || !strings.Contains(rec.Body.String(), ">Stop</button>") || !strings.Contains(rec.Body.String(), ">Restart</button>") {
		t.Fatalf("kontrol situs tidak tampil = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/sites/control", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"stop"},
	}, []*http.Cookie{cookie})
	site, _ = env.store.SiteByLabel(context.Background(), "blog")
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "control=stopped") || site.Enabled {
		t.Fatalf("stop situs = %d %q enabled=%v", rec.Code, rec.Header().Get("Location"), site.Enabled)
	}
	rec = doRequest(h, http.MethodPost, "/sites/control", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "action": {"restart"},
	}, []*http.Cookie{cookie})
	site, _ = env.store.SiteByLabel(context.Background(), "blog")
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "control=restarted") || !site.Enabled {
		t.Fatalf("restart situs = %d %q enabled=%v", rec.Code, rec.Header().Get("Location"), site.Enabled)
	}
	rec = doRequest(h, http.MethodGet, "/sites/detail?id="+itoa(site.ID)+"&log=php", nil, []*http.Cookie{cookie})
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "php-fpm log line") || !strings.Contains(body, "[2026] laravel log line") {
		t.Fatalf("log situs = %d %s", rec.Code, body)
	}
	rec = doRequest(h, http.MethodPost, "/sites/log/close", url.Values{
		"csrf_token": {csrf}, "id": {itoa(site.ID)}, "kind": {"php"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "log_closed=1") {
		t.Fatalf("tutup log = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if err := env.files.WriteText("alice", "sites/blog/storage/logs/laravel.log", "[2026] laravel log line\n[2026] new laravel line\n", 1); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(h, http.MethodGet, "/sites/detail?id="+itoa(site.ID)+"&log=php", nil, []*http.Cookie{cookie})
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Log baru") || !strings.Contains(body, "[2026] new laravel line") || strings.Contains(body, "[2026] laravel log line") {
		t.Fatalf("log setelah ditutup harus fresh = %d %s", rec.Code, body)
	}

	// User lain tidak boleh melihat detail, job, atau log situs Alice.
	createSiteUser(t, env, "bob")
	bobCookie := loginAs(t, h, "bob", "password123")
	for _, target := range []string{"/sites/detail?id=" + itoa(site.ID), "/sites/jobs/status?id=" + itoa(site.ID)} {
		rec = doRequest(h, http.MethodGet, target, nil, []*http.Cookie{bobCookie})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("user lain akses %s = %d, mau 404", target, rec.Code)
		}
	}
	// Situs static menolak aksi PHP.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"statik"}, "framework": {"static"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create static = %d %s", rec.Code, rec.Body.String())
	}
	staticSite, _ := env.store.SiteByLabel(context.Background(), "statik")
	rec = doRequest(h, http.MethodPost, "/sites/action", url.Values{
		"csrf_token": {csrf}, "id": {itoa(staticSite.ID)}, "action": {"composer"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("aksi pada static = %d, mau 400", rec.Code)
	}
}

func TestAppPHPCliAndCustomRuntime(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	createSiteUser(t, env, "alice")
	h := env.handler
	cookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/apps", cookie)

	rec := doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"phpapp"}, "command": {"php app.php"},
		"runtime": {"php"}, "runtime_version": {"8.3"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create app php = %d %s", rec.Code, rec.Body.String())
	}
	call := env.hosting.appsApplied["alice/phpapp"]
	if call.runtime != "php" || call.runtimeVersion != "8.3" {
		t.Fatalf("ApplyApp php salah: %+v", call)
	}
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"custom"}, "command": {"./server"},
		"runtime": {"custom"}, "runtime_version": {""},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create app custom = %d %s", rec.Code, rec.Body.String())
	}
	call = env.hosting.appsApplied["alice/custom"]
	if call.runtime != "custom" || call.runtimeVersion != "" {
		t.Fatalf("ApplyApp custom salah: %+v", call)
	}
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"custom2"}, "command": {"./server"},
		"runtime": {"custom"}, "runtime_version": {"8.3"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "custom") {
		t.Fatalf("custom dengan versi = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/apps", nil, []*http.Cookie{cookie})
	body := rec.Body.String()
	for _, want := range []string{"PHP CLI", "Custom / System", "php app.php", "./server"} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman apps tidak memuat %q", want)
		}
	}
	// Install dependency PHP lewat endpoint apps.
	ctx := context.Background()
	site, _ := env.store.SiteByLabel(ctx, "phpapp")
	app, _ := env.store.AppBySiteID(ctx, site.ID)
	rec = doRequest(h, http.MethodPost, "/apps/install-deps", url.Values{
		"csrf_token": {csrf}, "id": {itoa(app.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("install deps php = %d %s", rec.Code, rec.Body.String())
	}
	view := waitAppDeps(t, h, itoa(app.ID), cookie)
	if view.Error != "" || len(env.hosting.appDepsInstalled) != 1 || env.hosting.appDepsInstalled[0] != "alice:php:8.3" {
		t.Fatalf("install deps php salah: %+v %v", view, env.hosting.appDepsInstalled)
	}
	// Custom menolak tombol dependency.
	customSite, _ := env.store.SiteByLabel(ctx, "custom")
	customApp, _ := env.store.AppBySiteID(ctx, customSite.ID)
	rec = doRequest(h, http.MethodPost, "/apps/install-deps", url.Values{
		"csrf_token": {csrf}, "id": {itoa(customApp.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("install deps custom = %d, mau 400", rec.Code)
	}
}
