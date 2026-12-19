package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func waitAppDeps(t *testing.T, h http.Handler, id string, cookie *http.Cookie) appDepsView {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rec := doRequest(h, http.MethodGet, "/apps/install-deps/status?id="+id, nil, []*http.Cookie{cookie})
		if rec.Code == http.StatusOK {
			var view appDepsView
			if json.Unmarshal(rec.Body.Bytes(), &view) == nil && !view.Running && view.Done {
				return view
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job install dependency tidak selesai")
	return appDepsView{}
}

func TestAppInstallDependenciesFlow(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	createSiteUser(t, env, "alice")
	h := env.handler
	cookie := loginAs(t, h, "alice", "password123")
	csrf := pageCSRF(t, h, "/apps", cookie)

	rec := doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"pyapp"}, "workdir": {""},
		"command": {"python app.py"}, "runtime": {"python"}, "runtime_version": {"3.12"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create app = %d %s", rec.Code, rec.Body.String())
	}
	site, err := env.store.SiteByLabel(context.Background(), "pyapp")
	if err != nil {
		t.Fatal(err)
	}
	app, err := env.store.AppBySiteID(context.Background(), site.ID)
	if err != nil {
		t.Fatal(err)
	}

	rec = doRequest(h, http.MethodGet, "/apps", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Install Dependencies") {
		t.Fatalf("tombol install dependency tidak muncul: %d", rec.Code)
	}
	env.hosting.appDepsOutput = "installed"
	rec = doRequest(h, http.MethodPost, "/apps/install-deps", url.Values{
		"csrf_token": {csrf}, "id": {itoa(app.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/apps?deps=started" {
		t.Fatalf("POST install deps = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	view := waitAppDeps(t, h, itoa(app.ID), cookie)
	if view.Error != "" || !strings.Contains(view.Message, "Dependency terpasang") {
		t.Fatalf("status install sukses salah: %+v", view)
	}
	if len(env.hosting.appRefreshed) != 1 || env.hosting.appRefreshed[0] != "alice/pyapp" {
		t.Fatalf("RefreshApp tidak dipanggil: %v", env.hosting.appRefreshed)
	}
	if len(env.hosting.appDepsInstalled) != 1 || env.hosting.appDepsInstalled[0] != "alice:python:3.12" {
		t.Fatalf("InstallAppDependencies tidak dipanggil: %v", env.hosting.appDepsInstalled)
	}
	if !strings.Contains(strings.Join(env.hosting.appActions, ","), "restart:alice/pyapp") {
		t.Fatalf("app tidak di-restart setelah install: %v", env.hosting.appActions)
	}
	rec = doRequest(h, http.MethodGet, "/apps", nil, []*http.Cookie{cookie})
	if !strings.Contains(rec.Body.String(), "Dependency terpasang") || !strings.Contains(rec.Body.String(), "installed") {
		t.Fatalf("status/log dependency tidak tampil: %d", rec.Code)
	}

	env.hosting.failAppDeps = errors.New("jaringan gagal")
	rec = doRequest(h, http.MethodPost, "/apps/install-deps", url.Values{
		"csrf_token": {csrf}, "id": {itoa(app.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST install deps gagal = %d", rec.Code)
	}
	view = waitAppDeps(t, h, itoa(app.ID), cookie)
	if view.Error == "" || !strings.Contains(view.Error, "jaringan gagal") {
		t.Fatalf("error install tidak tercatat: %+v", view)
	}

	createSiteUser(t, env, "bob")
	bobCookie := loginAs(t, h, "bob", "password123")
	rec = doRequest(h, http.MethodGet, "/apps/install-deps/status?id="+itoa(app.ID), nil, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("user lain lihat status app = %d, mau 404", rec.Code)
	}
	rec = doRequest(h, http.MethodPost, "/apps/install-deps", url.Values{
		"csrf_token": {pageCSRF(t, h, "/apps", bobCookie)}, "id": {itoa(app.ID)},
	}, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("user lain install deps app = %d, mau 404", rec.Code)
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
