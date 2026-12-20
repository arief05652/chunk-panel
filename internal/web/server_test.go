package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/config"
	"github.com/arief05652/chunk-panel/internal/db"
	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/system"
)

type fakeAppCall struct {
	username       string
	label          string
	workdir        string
	command        string
	port           int
	runtime        string
	runtimeVersion string
}

type fakeHosting struct {
	provisioned       []string
	slices            map[string][3]int
	diskQuotas        map[string]int
	failProvision     error
	failSlice         error
	failQuota         error
	usage             map[string]system.Usage
	usageErr          error
	databaseUsage     map[string]int64
	failDBUsage       error
	phpApplied        map[string]int
	phpVersions       map[string]string
	phpDisabled       []string
	phpVersionOff     []string
	failPHP           error
	runtimeVersions   system.RuntimeVersions
	appsApplied       map[string]fakeAppCall
	appRefreshed      []string
	appDepsInstalled  []string
	appDepsOutput     string
	failAppDeps       error
	appActions        []string
	appStatus         map[string]string
	appLogs           map[string]string
	failApp           error
	failAppAction     error
	dbUsers           map[string]string
	databases         []string
	dropped           []string
	droppedUsers      []string
	removedUsers      []string
	dropAllDBs        []string
	frozen            []string
	thawed            []string
	failDB            error
	failRemove        error
	failFreeze        error
	failThaw          error
	toolUVVersion     string
	toolNVMVersion    string
	runtimeInstalls   []string
	runtimeUninstalls []string
	runtimeUpdates    []string
	failRuntime       error
	siteCommands      []string
	siteDepsInstalled []string
	sitePrepared      []string
	siteServices      []string
	siteRemoved       []string
	siteLogs          map[string]string
	sitePHPStatus     string
	sitePHPStopped    []string
	sitePHPRestarted  []string
	sitePHPLog        string
	siteActionBlock   chan struct{}
	siteActionStarted chan struct{}
	failSiteAction    error
}

func appKey(username, label string) string {
	return username + "/" + label
}

func (f *fakeHosting) ApplyApp(_ context.Context, username, label, workdir, command string, port int, runtime, runtimeVersion string) error {
	if f.failApp != nil {
		return f.failApp
	}
	if f.appsApplied == nil {
		f.appsApplied = map[string]fakeAppCall{}
	}
	if f.appStatus == nil {
		f.appStatus = map[string]string{}
	}
	f.appsApplied[appKey(username, label)] = fakeAppCall{username: username, label: label, workdir: workdir, command: command, port: port, runtime: runtime, runtimeVersion: runtimeVersion}
	f.appStatus[appKey(username, label)] = "active"
	return nil
}

func (f *fakeHosting) RefreshApp(_ context.Context, username, label, _, _ string, _ int, _, _ string) error {
	f.appRefreshed = append(f.appRefreshed, appKey(username, label))
	return nil
}

func (f *fakeHosting) InstallAppDependencies(_ context.Context, username, _, runtime, runtimeVersion string) (string, error) {
	if f.failAppDeps != nil {
		return "", f.failAppDeps
	}
	f.appDepsInstalled = append(f.appDepsInstalled, username+":"+runtime+":"+runtimeVersion)
	return f.appDepsOutput, nil
}

func (f *fakeHosting) StartApp(_ context.Context, username, label string) error {
	if f.failAppAction != nil {
		return f.failAppAction
	}
	f.appActions = append(f.appActions, "start:"+appKey(username, label))
	if f.appStatus == nil {
		f.appStatus = map[string]string{}
	}
	f.appStatus[appKey(username, label)] = "active"
	return nil
}

func (f *fakeHosting) StopApp(_ context.Context, username, label string) error {
	if f.failAppAction != nil {
		return f.failAppAction
	}
	f.appActions = append(f.appActions, "stop:"+appKey(username, label))
	if f.appStatus == nil {
		f.appStatus = map[string]string{}
	}
	f.appStatus[appKey(username, label)] = "inactive"
	return nil
}

func (f *fakeHosting) RestartApp(_ context.Context, username, label string) error {
	if f.failAppAction != nil {
		return f.failAppAction
	}
	f.appActions = append(f.appActions, "restart:"+appKey(username, label))
	if f.appStatus == nil {
		f.appStatus = map[string]string{}
	}
	f.appStatus[appKey(username, label)] = "active"
	return nil
}

func (f *fakeHosting) DisableApp(_ context.Context, username, label string) error {
	if f.failAppAction != nil {
		return f.failAppAction
	}
	f.appActions = append(f.appActions, "disable:"+appKey(username, label))
	return nil
}

func (f *fakeHosting) AppStatus(_ context.Context, username, label string) (string, error) {
	if status, ok := f.appStatus[appKey(username, label)]; ok {
		return status, nil
	}
	return "inactive", nil
}

func (f *fakeHosting) AppLogs(_ context.Context, username, label string, _ int) (string, error) {
	return f.appLogs[appKey(username, label)], nil
}

func (f *fakeHosting) ApplyPHP(_ context.Context, username string, ramMB int, version string) error {
	if f.failPHP != nil {
		return f.failPHP
	}
	if f.phpApplied == nil {
		f.phpApplied = map[string]int{}
	}
	if f.phpVersions == nil {
		f.phpVersions = map[string]string{}
	}
	f.phpApplied[username] = ramMB
	f.phpVersions[username] = version
	return nil
}

func (f *fakeHosting) DisablePHPVersion(_ context.Context, username, version string) error {
	f.phpDisabled = append(f.phpDisabled, username)
	f.phpVersionOff = append(f.phpVersionOff, username+":"+version)
	return nil
}

func (f *fakeHosting) RuntimeVersions() system.RuntimeVersions {
	if len(f.runtimeVersions.PHP) == 0 && len(f.runtimeVersions.Node) == 0 && len(f.runtimeVersions.Python) == 0 {
		return system.RuntimeVersions{
			PHP:    []string{"8.3", "8.2"},
			Node:   []string{"22", "20"},
			Python: []string{"3.12", "3.11"},
		}
	}
	return f.runtimeVersions
}

func (f *fakeHosting) DisablePHP(_ context.Context, username string) error {
	f.phpDisabled = append(f.phpDisabled, username)
	return nil
}

func (f *fakeHosting) Usage(_ context.Context, username string) (system.Usage, error) {
	if f.usageErr != nil {
		return system.Usage{}, f.usageErr
	}
	if u, ok := f.usage[username]; ok {
		return u, nil
	}
	return system.Usage{}, nil
}

func (f *fakeHosting) ProvisionUser(_ context.Context, username string) error {
	if f.failProvision != nil {
		return f.failProvision
	}
	f.provisioned = append(f.provisioned, username)
	return nil
}

func (f *fakeHosting) ApplySlice(_ context.Context, username string, ramMB, cpuPercent, maxTasks int) error {
	if f.failSlice != nil {
		return f.failSlice
	}
	if f.slices == nil {
		f.slices = map[string][3]int{}
	}
	f.slices[username] = [3]int{ramMB, cpuPercent, maxTasks}
	return nil
}

func (f *fakeHosting) ApplyDiskQuota(_ context.Context, username string, diskMB int) error {
	if f.failQuota != nil {
		return f.failQuota
	}
	if f.diskQuotas == nil {
		f.diskQuotas = map[string]int{}
	}
	f.diskQuotas[username] = diskMB
	return nil
}

func (f *fakeHosting) DatabaseUsage(_ context.Context, username string) (int64, error) {
	if f.failDBUsage != nil {
		return 0, f.failDBUsage
	}
	return f.databaseUsage[username], nil
}

func (f *fakeHosting) EnsureDatabaseUser(_ context.Context, username, password string) error {
	if f.failDB != nil {
		return f.failDB
	}
	if f.dbUsers == nil {
		f.dbUsers = map[string]string{}
	}
	f.dbUsers[username] = password
	return nil
}

func (f *fakeHosting) SetDatabasePassword(_ context.Context, username, password string) error {
	if f.failDB != nil {
		return f.failDB
	}
	if f.dbUsers == nil {
		f.dbUsers = map[string]string{}
	}
	f.dbUsers[username] = password
	return nil
}

func (f *fakeHosting) CreateDatabase(_ context.Context, username, label, _ string) error {
	if f.failDB != nil {
		return f.failDB
	}
	f.databases = append(f.databases, username+"/"+label)
	return nil
}

func (f *fakeHosting) DropDatabase(_ context.Context, username, label string) error {
	if f.failDB != nil {
		return f.failDB
	}
	f.dropped = append(f.dropped, username+"/"+label)
	return nil
}

func (f *fakeHosting) DropDatabaseUser(_ context.Context, username string) error {
	if f.failDB != nil {
		return f.failDB
	}
	f.droppedUsers = append(f.droppedUsers, username)
	return nil
}

func (f *fakeHosting) FreezeUser(_ context.Context, username string) error {
	if f.failFreeze != nil {
		return f.failFreeze
	}
	f.frozen = append(f.frozen, username)
	return nil
}

func (f *fakeHosting) UnfreezeUser(_ context.Context, username string) error {
	if f.failThaw != nil {
		return f.failThaw
	}
	f.thawed = append(f.thawed, username)
	return nil
}

func (f *fakeHosting) DropAllUserDatabases(_ context.Context, username string) error {
	if f.failDB != nil {
		return f.failDB
	}
	f.dropAllDBs = append(f.dropAllDBs, username)
	return nil
}

func (f *fakeHosting) RuntimeToolVersions(_ context.Context) (string, string) {
	return f.toolUVVersion, f.toolNVMVersion
}

func (f *fakeHosting) InstallRuntime(_ context.Context, runtime, version string) error {
	if f.failRuntime != nil {
		return f.failRuntime
	}
	f.runtimeInstalls = append(f.runtimeInstalls, runtime+":"+version)
	return nil
}

func (f *fakeHosting) UninstallRuntime(_ context.Context, runtime, version string) error {
	if f.failRuntime != nil {
		return f.failRuntime
	}
	f.runtimeUninstalls = append(f.runtimeUninstalls, runtime+":"+version)
	return nil
}

func (f *fakeHosting) UpdateRuntimeTool(_ context.Context, tool string) error {
	if f.failRuntime != nil {
		return f.failRuntime
	}
	f.runtimeUpdates = append(f.runtimeUpdates, tool)
	return nil
}

func (f *fakeHosting) RemoveUser(_ context.Context, username string) error {
	if f.failRemove != nil {
		return f.failRemove
	}
	f.removedUsers = append(f.removedUsers, username)
	return nil
}

type testEnv struct {
	handler http.Handler
	store   *store.Store
	hosting *fakeHosting
	files   *files.Manager
	server  *Server
}

func (f *fakeHosting) RunSiteCommand(_ context.Context, username, label, phpVersion, command string) (string, error) {
	if f.failSiteAction != nil {
		return "", f.failSiteAction
	}
	f.siteCommands = append(f.siteCommands, username+":"+label+":"+phpVersion+":"+command)
	if f.siteActionStarted != nil {
		select {
		case f.siteActionStarted <- struct{}{}:
		default:
		}
	}
	if f.siteActionBlock != nil {
		<-f.siteActionBlock
	}
	return "ok", nil
}

func (f *fakeHosting) InstallSiteDependencies(_ context.Context, username, label, phpVersion string) (string, error) {
	if f.failSiteAction != nil {
		return "", f.failSiteAction
	}
	f.siteDepsInstalled = append(f.siteDepsInstalled, username+":"+label+":"+phpVersion)
	return "composer ok", nil
}

func (f *fakeHosting) PrepareSite(_ context.Context, username, label, phpVersion, framework string) (string, error) {
	if f.failSiteAction != nil {
		return "", f.failSiteAction
	}
	f.sitePrepared = append(f.sitePrepared, username+":"+label+":"+framework)
	return "prepare ok", nil
}

func (f *fakeHosting) ApplySiteServices(_ context.Context, username, label, phpVersion string, queue, scheduler bool) error {
	if f.failSiteAction != nil {
		return f.failSiteAction
	}
	f.siteServices = append(f.siteServices, username+":"+label+":"+strconv.FormatBool(queue)+":"+strconv.FormatBool(scheduler))
	return nil
}

func (f *fakeHosting) RemoveSiteServices(_ context.Context, username, label string) error {
	f.siteRemoved = append(f.siteRemoved, username+":"+label)
	return nil
}

func (f *fakeHosting) SiteServiceLogs(_ context.Context, username, label, kind string, _ int, _ time.Time) (string, error) {
	if f.siteLogs != nil {
		return f.siteLogs[username+"/"+label+"/"+kind], nil
	}
	return "", nil
}

func (f *fakeHosting) SitePHPStatus(_ context.Context, _, _ string) (string, error) {
	if f.sitePHPStatus != "" {
		return f.sitePHPStatus, nil
	}
	return "active", nil
}

func (f *fakeHosting) StopSitePHP(_ context.Context, username, version string) error {
	if f.failSiteAction != nil {
		return f.failSiteAction
	}
	f.sitePHPStopped = append(f.sitePHPStopped, username+":"+version)
	f.sitePHPStatus = "inactive"
	return nil
}

func (f *fakeHosting) RestartSitePHP(_ context.Context, username, version string) error {
	if f.failSiteAction != nil {
		return f.failSiteAction
	}
	f.sitePHPRestarted = append(f.sitePHPRestarted, username+":"+version)
	f.sitePHPStatus = "active"
	return nil
}

func (f *fakeHosting) SitePHPLogs(_ context.Context, _, _ string, _ int, _ time.Time, _ int64) (string, error) {
	if f.failSiteAction != nil {
		return "", f.failSiteAction
	}
	return f.sitePHPLog, nil
}

func newTestEnv(t *testing.T) testEnv {
	t.Helper()
	return newTestEnvWithConfig(t, nil)
}

func newTestEnvWithConfig(t *testing.T, mutate func(*config.Config)) testEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = filepath.Join(dir, "data")
	cfg.HostingRoot = filepath.Join(dir, "hosting")
	cfg.DBKeyPath = filepath.Join(dir, "keys", "db.key")
	cfg.SSOKeyPath = filepath.Join(dir, "keys", "sso.key")
	cfg.PHPMYAdminRoot = filepath.Join(dir, "phpmyadmin")
	cfg.PHPMYAdminSocket = filepath.Join(dir, "phpmyadmin.sock")
	if mutate != nil {
		mutate(&cfg)
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	st := store.New(database)
	hash, err := auth.HashPassword("password123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(context.Background(), "admin", hash, "admin"); err != nil {
		t.Fatal(err)
	}
	hosting := &fakeHosting{slices: map[string][3]int{}, usage: map[string]system.Usage{}}
	fm := files.NewManager(cfg.HostingRoot, func(string) (int, int, error) {
		return os.Getuid(), os.Getgid(), nil
	})
	srv, err := NewWithFiles(cfg, st, hosting, fm)
	if err != nil {
		t.Fatal(err)
	}
	return testEnv{handler: srv.Handler(), store: st, hosting: hosting, files: fm, server: srv}
}

func doRequest(h http.Handler, method, target string, form url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
	return doHostRequest(h, "panel.chunk.my.id", method, target, form, cookies)
}

func doHostRequest(h http.Handler, host, method, target string, form url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, body)
	req.Host = host
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

var csrfRe = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

func extractCSRF(t *testing.T, body string) string {
	t.Helper()
	m := csrfRe.FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatalf("csrf token tidak ditemukan di body: %s", body)
	}
	return m[1]
}

func loginAs(t *testing.T, h http.Handler, username, password string) *http.Cookie {
	t.Helper()
	rec := doRequest(h, http.MethodGet, "/login", nil, nil)
	csrfCookie := findCookie(rec.Result().Cookies(), csrfCookieName)
	if csrfCookie == nil {
		t.Fatal("cookie CSRF tidak diset")
	}
	csrf := extractCSRF(t, rec.Body.String())
	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {csrf},
		"username":   {username},
		"password":   {password},
	}, []*http.Cookie{csrfCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("login %s = %d %q", username, rec.Code, rec.Header().Get("Location"))
	}
	sessionCookie := findCookie(rec.Result().Cookies(), sessionCookieName)
	if sessionCookie == nil {
		t.Fatal("session cookie tidak diset")
	}
	return sessionCookie
}

func pageCSRF(t *testing.T, h http.Handler, path string, sessionCookie *http.Cookie) string {
	t.Helper()
	rec := doRequest(h, http.MethodGet, path, nil, []*http.Cookie{sessionCookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", path, rec.Code)
	}
	return extractCSRF(t, rec.Body.String())
}

func TestHealthz(t *testing.T) {
	env := newTestEnv(t)
	rec := doRequest(env.handler, http.MethodGet, "/healthz", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, mau 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("body healthz salah: %s", rec.Body.String())
	}
}

func TestLandingPagePublic(t *testing.T) {
	env := newTestEnv(t)
	rec := doRequest(env.handler, http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, mau 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Chunk Panel", "Masuk ke akun", "Fitur Chunk Panel", "wa.me/6281234567890", "Hubungi via WhatsApp", `href="/docs"`, `src="/static/app.js?`} {
		if !strings.Contains(body, want) {
			t.Errorf("landing tidak memuat %q", want)
		}
	}
	if strings.Contains(body, "Kelola User") {
		t.Error("landing publik tidak boleh menampilkan menu admin")
	}

	rec = doRequest(env.handler, http.MethodGet, "/static/app.js", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.Len() < 1000 {
		t.Fatalf("GET /static/app.js = %d, %d byte", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control static = %q, mau no-store", rec.Header().Get("Cache-Control"))
	}
}

func TestDocsPagePublic(t *testing.T) {
	env := newTestEnv(t)
	rec := doRequest(env.handler, http.MethodGet, "/docs", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /docs = %d, mau 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Dokumentasi Chunk Panel",
		"Mulai cepat",
		"Panduan Laravel lengkap",
		"Situs Web",
		"File Manager dan SFTP",
		"Troubleshooting",
		"Cek berhasil",
		"Extract to folder",
		"Tutup Log",
		`src="/static/docs/login.png?`,
		`src="/static/docs/site-detail.png?`,
		"Kelola User",
	} {
		if want == "Kelola User" {
			if strings.Contains(body, want) {
				t.Error("dokumentasi user tidak boleh memuat menu admin")
			}
			continue
		}
		if !strings.Contains(body, want) {
			t.Errorf("docs tidak memuat %q", want)
		}
	}

	rec = doRequest(env.handler, http.MethodGet, "/static/docs/login.png", nil, nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/png") {
		t.Fatalf("GET screenshot docs = %d, %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	createSiteUser(t, env, "alice")
	userCookie := loginAs(t, env.handler, "alice", "password123")
	rec = doRequest(env.handler, http.MethodGet, "/dashboard", nil, []*http.Cookie{userCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="/docs"`) {
		t.Fatalf("sidebar user tidak memuat link dokumentasi: %d", rec.Code)
	}

	adminCookie := loginAs(t, env.handler, "admin", "password123")
	rec = doRequest(env.handler, http.MethodGet, "/admin", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `href="/docs"`) {
		t.Fatalf("sidebar admin tidak boleh memuat link dokumentasi: %d", rec.Code)
	}
}

func TestLandingPageLoggedInShowsOpenPanel(t *testing.T) {
	env := newTestEnv(t)
	adminCookie := loginAs(t, env.handler, "admin", "password123")
	rec := doRequest(env.handler, http.MethodGet, "/", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Buka Panel") {
		t.Error("landing untuk user login harus menampilkan Buka Panel")
	}
	if strings.Contains(body, `href="/login"`) {
		t.Error("landing untuk user login tidak perlu menampilkan link login")
	}
}

func TestDevModeLiveReload(t *testing.T) {
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.DevMode = true
	})
	rec := doRequest(env.handler, http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `src="/__dev/reload.js"`) {
		t.Fatalf("landing dev tidak memuat reload script: %d", rec.Code)
	}

	rec = doRequest(env.handler, http.MethodGet, "/__dev/version", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version"`) {
		t.Fatalf("GET /__dev/version = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(env.handler, http.MethodGet, "/__dev/reload.js", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/__dev/version") {
		t.Fatalf("GET /__dev/reload.js = %d", rec.Code)
	}

	prod := newTestEnv(t)
	rec = doRequest(prod.handler, http.MethodGet, "/__dev/version", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("endpoint dev harus mati di production, dapat %d", rec.Code)
	}
}

func TestDashboardRequiresLogin(t *testing.T) {
	env := newTestEnv(t)
	rec := doRequest(env.handler, http.MethodGet, "/dashboard", nil, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("harus redirect ke /login, dapat %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestLoginFlowAndLogout(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler

	rec := doRequest(h, http.MethodGet, "/login", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /login = %d", rec.Code)
	}
	csrfCookie := findCookie(rec.Result().Cookies(), csrfCookieName)
	if csrfCookie == nil {
		t.Fatal("cookie CSRF tidak diset")
	}
	csrf := extractCSRF(t, rec.Body.String())
	if !strings.Contains(rec.Body.String(), "Hubungi admin via WhatsApp") || !strings.Contains(rec.Body.String(), "wa.me/6281234567890") {
		t.Fatal("halaman login harus memuat link WhatsApp")
	}

	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {csrf},
		"username":   {"admin"},
		"password":   {"password123"},
	}, []*http.Cookie{csrfCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("login = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	sessionCookie := findCookie(rec.Result().Cookies(), sessionCookieName)
	if sessionCookie == nil || sessionCookie.Value == "" {
		t.Fatal("session cookie tidak diset")
	}
	if !sessionCookie.HttpOnly {
		t.Fatal("session cookie harus HttpOnly")
	}

	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{sessionCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/users" {
		t.Fatalf("dashboard admin harus redirect ke kelola user: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{sessionCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "admin") {
		t.Fatalf("halaman admin = %d, body tidak memuat admin", rec.Code)
	}
	logoutCSRF := extractCSRF(t, rec.Body.String())

	// Login page redirect ke dashboard jika sudah login.
	rec = doRequest(h, http.MethodGet, "/login", nil, []*http.Cookie{sessionCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/dashboard" {
		t.Fatalf("GET /login saat sudah login = %d %q", rec.Code, rec.Header().Get("Location"))
	}

	rec = doRequest(h, http.MethodPost, "/logout", url.Values{}, []*http.Cookie{sessionCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("logout tanpa CSRF = %d, mau 403", rec.Code)
	}

	rec = doRequest(h, http.MethodPost, "/logout", url.Values{"csrf_token": {logoutCSRF}}, []*http.Cookie{sessionCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("logout = %d %q", rec.Code, rec.Header().Get("Location"))
	}

	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{sessionCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("session setelah logout masih berlaku: %d", rec.Code)
	}
}

func TestLoginRejectsBadCSRF(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	rec := doRequest(h, http.MethodGet, "/login", nil, nil)
	csrfCookie := findCookie(rec.Result().Cookies(), csrfCookieName)
	if csrfCookie == nil {
		t.Fatal("cookie CSRF tidak diset")
	}

	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"username": {"admin"},
		"password": {"password123"},
	}, []*http.Cookie{csrfCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("login tanpa CSRF = %d, mau 403", rec.Code)
	}

	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {"salah"},
		"username":   {"admin"},
		"password":   {"password123"},
	}, []*http.Cookie{csrfCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("login CSRF salah = %d, mau 403", rec.Code)
	}
}

func TestLoginRateLimited(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	rec := doRequest(h, http.MethodGet, "/login", nil, nil)
	csrfCookie := findCookie(rec.Result().Cookies(), csrfCookieName)
	csrf := extractCSRF(t, rec.Body.String())
	for i := 0; i < maxLoginAttempts; i++ {
		rec = doRequest(h, http.MethodPost, "/login", url.Values{
			"csrf_token": {csrf},
			"username":   {"admin"},
			"password":   {"salahbanget"},
		}, []*http.Cookie{csrfCookie})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("percobaan %d = %d, mau 401", i+1, rec.Code)
		}
	}
	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {csrf},
		"username":   {"admin"},
		"password":   {"password123"},
	}, []*http.Cookie{csrfCookie})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("setelah batas = %d, mau 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 harus memuat Retry-After")
	}
}

func TestSecurityHeadersAndHSTS(t *testing.T) {
	env := newTestEnv(t)
	rec := doRequest(env.handler, http.MethodGet, "/login", nil, nil)
	for _, key := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if rec.Header().Get(key) == "" {
			t.Errorf("header %s kosong", key)
		}
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS tidak boleh dikirim lewat HTTP polos")
	}

	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	req.Host = "panel.chunk.my.id"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Error("HSTS harus dikirim saat HTTPS")
	}
}

func TestLoginWrongPassword(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	rec := doRequest(h, http.MethodGet, "/login", nil, nil)
	csrfCookie := findCookie(rec.Result().Cookies(), csrfCookieName)
	csrf := extractCSRF(t, rec.Body.String())

	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {csrf},
		"username":   {"admin"},
		"password":   {"salahbanget"},
	}, []*http.Cookie{csrfCookie})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("password salah = %d, mau 401", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "password123") {
		t.Fatal("body tidak boleh membocorkan password")
	}
}

func TestAccountPageShowsSFTPInfo(t *testing.T) {
	env := newTestEnv(t)
	createSiteUser(t, env, "alice")
	userCookie := loginAs(t, env.handler, "alice", "password123")
	rec := doRequest(env.handler, http.MethodGet, "/account", nil, []*http.Cookie{userCookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /account = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"sftp.chunk.my.id", "2222", "alice", "256 MB", "50%", "1.0 GB"} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman akun tidak memuat %q", want)
		}
	}
}

func TestAdminUserLifecycle(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)

	// Buat user.
	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":  {csrf},
		"username":    {"alice"},
		"password":    {"password123"},
		"ram_mb":      {"512"},
		"cpu_percent": {"150"},
		"disk_mb":     {"2048"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/users" {
		t.Fatalf("create user = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(env.hosting.provisioned) != 1 || env.hosting.provisioned[0] != "alice" {
		t.Fatalf("provision tidak dipanggil: %v", env.hosting.provisioned)
	}
	if env.hosting.slices["alice"] != [3]int{512, 150, 512} {
		t.Fatalf("slice salah: %v", env.hosting.slices)
	}
	if env.hosting.diskQuotas["alice"] != 2048 {
		t.Fatalf("quota disk tidak diterapkan: %v", env.hosting.diskQuotas)
	}
	alice, err := env.store.UserByUsername(context.Background(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	if alice.Role != "user" || alice.Disabled || alice.RAMMB != 512 || alice.CPUPercent != 150 || alice.DiskMB != 2048 {
		t.Fatalf("data user salah: %+v", alice)
	}

	// Detail user.
	rec = doRequest(h, http.MethodGet, "/admin/users/alice", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "alice") {
		t.Fatalf("detail user = %d", rec.Code)
	}

	// Update limit.
	csrf = pageCSRF(t, h, "/admin/users/alice", adminCookie)
	rec = doRequest(h, http.MethodPost, "/admin/users/alice/limits", url.Values{
		"csrf_token":  {csrf},
		"ram_mb":      {"1024"},
		"cpu_percent": {"200"},
		"disk_mb":     {"4096"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update limits = %d", rec.Code)
	}
	if env.hosting.slices["alice"] != [3]int{1024, 200, 512} {
		t.Fatalf("slice tidak update: %v", env.hosting.slices)
	}
	if env.hosting.diskQuotas["alice"] != 4096 {
		t.Fatalf("quota disk tidak update: %v", env.hosting.diskQuotas)
	}
	alice, _ = env.store.UserByUsername(context.Background(), "alice")
	if alice.RAMMB != 1024 || alice.CPUPercent != 200 || alice.DiskMB != 4096 {
		t.Fatalf("limit DB tidak update: %+v", alice)
	}
	aliceFileCookie := loginAs(t, h, "alice", "password123")
	rec = doRequest(h, http.MethodGet, "/files", nil, []*http.Cookie{aliceFileCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "4.0 GB") {
		t.Fatalf("file manager tidak memakai kuota disk baru: %d", rec.Code)
	}

	// Reset password: password lama gagal, password baru berhasil.
	rec = doRequest(h, http.MethodPost, "/admin/users/alice/password", url.Values{
		"csrf_token": {csrf},
		"password":   {"newpassword123"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reset password = %d", rec.Code)
	}
	loginPage := doRequest(h, http.MethodGet, "/login", nil, nil)
	loginCSRF := extractCSRF(t, loginPage.Body.String())
	loginCookie := findCookie(loginPage.Result().Cookies(), csrfCookieName)
	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {loginCSRF},
		"username":   {"alice"},
		"password":   {"password123"},
	}, []*http.Cookie{loginCookie})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("password lama masih bisa: %d", rec.Code)
	}
	aliceCookie := loginAs(t, h, "alice", "newpassword123")

	// User biasa tidak boleh akses admin.
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user biasa akses admin = %d, mau 403", rec.Code)
	}

	// Disable user: login ditolak dan session lama tidak berlaku.
	csrf = pageCSRF(t, h, "/admin/users/alice", adminCookie)
	rec = doRequest(h, http.MethodPost, "/admin/users/alice/status", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("disable user = %d", rec.Code)
	}
	alice, _ = env.store.UserByUsername(context.Background(), "alice")
	if !alice.Disabled {
		t.Fatal("user tidak disabled di DB")
	}
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("session user disabled masih berlaku: %d", rec.Code)
	}
	loginPage = doRequest(h, http.MethodGet, "/login", nil, nil)
	loginCSRF = extractCSRF(t, loginPage.Body.String())
	loginCookie = findCookie(loginPage.Result().Cookies(), csrfCookieName)
	rec = doRequest(h, http.MethodPost, "/login", url.Values{
		"csrf_token": {loginCSRF},
		"username":   {"alice"},
		"password":   {"newpassword123"},
	}, []*http.Cookie{loginCookie})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("user disabled masih bisa login: %d", rec.Code)
	}

	// Enable user kembali.
	csrf = pageCSRF(t, h, "/admin/users/alice", adminCookie)
	rec = doRequest(h, http.MethodPost, "/admin/users/alice/status", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("enable user = %d", rec.Code)
	}
	loginAs(t, h, "alice", "newpassword123")

	// Admin tidak bisa menonaktifkan diri sendiri.
	csrf = pageCSRF(t, h, "/admin/users/admin", adminCookie)
	rec = doRequest(h, http.MethodPost, "/admin/users/admin/status", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("self disable = %d, mau 400", rec.Code)
	}
	admin, _ := env.store.UserByUsername(context.Background(), "admin")
	if admin.Disabled {
		t.Fatal("admin tidak boleh disabled")
	}
}

func TestAdminCreateUserRollbackOnProvisionFailure(t *testing.T) {
	env := newTestEnv(t)
	env.hosting.failProvision = errors.New("useradd gagal")
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)

	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":  {csrf},
		"username":    {"bob"},
		"password":    {"password123"},
		"ram_mb":      {"256"},
		"cpu_percent": {"50"},
		"disk_mb":     {"1024"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("provision gagal = %d, mau 500", rec.Code)
	}
	if _, err := env.store.UserByUsername(context.Background(), "bob"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("user bob harus di-rollback, err=%v", err)
	}
	if _, ok := env.hosting.slices["bob"]; ok {
		t.Fatal("slice tidak boleh diterapkan saat provisioning gagal")
	}
}

func TestAdminCreateUserRollbackOnQuotaFailure(t *testing.T) {
	env := newTestEnv(t)
	env.hosting.failQuota = errors.New("setquota gagal")
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)

	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":  {csrf},
		"username":    {"bob"},
		"password":    {"password123"},
		"ram_mb":      {"256"},
		"cpu_percent": {"50"},
		"disk_mb":     {"1024"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("quota gagal = %d, mau 500", rec.Code)
	}
	if _, err := env.store.UserByUsername(context.Background(), "bob"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("user bob harus di-rollback, err=%v", err)
	}
}

func TestAdminCreateUserValidation(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)

	// Tanpa CSRF.
	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"username":    {"bob"},
		"password":    {"password123"},
		"ram_mb":      {"256"},
		"cpu_percent": {"50"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create tanpa CSRF = %d, mau 403", rec.Code)
	}

	// Username invalid.
	rec = doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":  {csrf},
		"username":    {"Bad Name"},
		"password":    {"password123"},
		"ram_mb":      {"256"},
		"cpu_percent": {"50"},
		"disk_mb":     {"1024"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("username invalid = %d, mau 400", rec.Code)
	}
	if len(env.hosting.provisioned) != 0 {
		t.Fatal("provision tidak boleh dipanggil untuk input invalid")
	}

	// Disk di bawah minimum.
	rec = doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":  {csrf},
		"username":    {"bob"},
		"password":    {"password123"},
		"ram_mb":      {"256"},
		"cpu_percent": {"50"},
		"disk_mb":     {"32"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "disk harus 64-102400 MB") {
		t.Fatalf("disk invalid = %d", rec.Code)
	}
	if len(env.hosting.provisioned) != 0 {
		t.Fatal("provision tidak boleh dipanggil untuk disk invalid")
	}
}

func TestUsageMonitoringDashboardAdminAndAPI(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)
	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":  {csrf},
		"username":    {"alice"},
		"password":    {"password123"},
		"ram_mb":      {"256"},
		"cpu_percent": {"50"},
		"disk_mb":     {"1024"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create alice = %d %s", rec.Code, rec.Body.String())
	}
	if err := env.files.Mkdir("alice", "site"); err != nil {
		t.Fatal(err)
	}
	if err := env.files.WriteText("alice", "site/index.html", "halo", 1024); err != nil {
		t.Fatal(err)
	}
	env.hosting.usage["alice"] = system.Usage{
		Available:   true,
		ActiveState: "active",
		CPUKnown:    true,
		CPUPercent:  25,
		MemoryKnown: true,
		MemoryBytes: 64 << 20,
		TasksKnown:  true,
		Tasks:       3,
	}

	// API tanpa login harus 401 JSON.
	rec = doRequest(h, http.MethodGet, "/api/usage", nil, nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"error":"unauthorized"`) {
		t.Fatalf("API tanpa login = %d %s", rec.Code, rec.Body.String())
	}

	aliceCookie := loginAs(t, h, "alice", "password123")
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{aliceCookie})
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET dashboard = %d", rec.Code)
	}
	for _, want := range []string{"Monitoring Resource", "Auto-refresh 5 detik", `data-usage-root`, `data-usage-url="/api/usage"`, "25.0%", "64.0 MB", "Slice aktif", `src="/static/app.js?`} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard tidak memuat %q", want)
		}
	}
	if strings.Contains(body, "Kelola User") {
		t.Error("dashboard user biasa tidak boleh menampilkan menu admin")
	}
	if strings.Contains(body, "ZgotmplZ") || strings.Contains(body, `style="width`) {
		t.Error("dashboard memuat inline style yang diblokir CSP")
	}
	if !strings.Contains(body, `panel-donut`) {
		t.Error("dashboard tidak memuat grafik donut")
	}

	// API hanya mengembalikan usage user sendiri, query username diabaikan.
	rec = doRequest(h, http.MethodGet, "/api/usage?username=admin", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/usage = %d %s", rec.Code, rec.Body.String())
	}
	var usageResp struct {
		Username      string `json:"username"`
		CPUDisplay    string `json:"cpu_display"`
		CPUBar        int    `json:"cpu_bar"`
		MemoryDisplay string `json:"memory_display"`
		MemoryBar     int    `json:"memory_bar"`
		DiskDisplay   string `json:"disk_display"`
		TasksDisplay  string `json:"tasks_display"`
		Status        string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &usageResp); err != nil {
		t.Fatalf("decode /api/usage: %v", err)
	}
	if usageResp.Username != "alice" || usageResp.CPUDisplay != "25.0%" || usageResp.CPUBar != 50 ||
		usageResp.MemoryDisplay != "64.0 MB" || usageResp.MemoryBar != 25 || usageResp.TasksDisplay != "3" || usageResp.Status != "Slice aktif" {
		t.Fatalf("respons usage salah: %+v", usageResp)
	}
	if usageResp.DiskDisplay == "" || usageResp.DiskDisplay == "—" {
		t.Fatalf("disk usage kosong: %+v", usageResp)
	}

	// Admin melihat usage semua user di daftar dan detail.
	rec = doRequest(h, http.MethodGet, "/admin/users", nil, []*http.Cookie{adminCookie})
	body = rec.Body.String()
	for _, want := range []string{"Ringkasan Resource", "Total User", "Alokasi RAM", "Alokasi CPU", "Alokasi Disk", "25.0%", "64.0 MB", "name=\"disk_mb\""} {
		if !strings.Contains(body, want) {
			t.Errorf("admin users tidak memuat %q", want)
		}
	}
	rec = doRequest(h, http.MethodGet, "/admin/users/alice", nil, []*http.Cookie{adminCookie})
	body = rec.Body.String()
	for _, want := range []string{"Monitoring Resource", "25.0%", "64.0 MB", "name=\"disk_mb\"", "value=\"1024\"", "panel-donut"} {
		if !strings.Contains(body, want) {
			t.Errorf("admin detail tidak memuat %q", want)
		}
	}

	// Dashboard admin menampilkan agregat seluruh user, bukan hanya akun admin.
	rec = doRequest(h, http.MethodGet, "/admin", nil, []*http.Cookie{adminCookie})
	body = rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin = %d", rec.Code)
	}
	for _, want := range []string{"Ringkasan Resource Semua User", "panel-donut", "64.0 MB", "25.0%", `data-usage-url="/api/admin/usage"`} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard admin tidak memuat %q", want)
		}
	}
	rec = doRequest(h, http.MethodGet, "/api/admin/usage", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ram_used":"64.0 MB"`) || !strings.Contains(rec.Body.String(), `"cpu_used":"25.0%"`) {
		t.Fatalf("GET /api/admin/usage = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/api/admin/usage", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("user biasa GET /api/admin/usage = %d, mau 403", rec.Code)
	}

	// Error monitoring tidak boleh membuat halaman gagal.
	env.hosting.usageErr = errors.New("systemctl tidak tersedia")
	rec = doRequest(h, http.MethodGet, "/dashboard", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Monitoring tidak tersedia") {
		t.Fatalf("dashboard saat error = %d", rec.Code)
	}
	rec = doRequest(h, http.MethodGet, "/api/usage", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Monitoring systemd tidak tersedia.") {
		t.Fatalf("API saat error = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAdminDiskQuotaUpdateValidation(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)
	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":  {csrf},
		"username":    {"bob"},
		"password":    {"password123"},
		"ram_mb":      {"256"},
		"cpu_percent": {"50"},
		"disk_mb":     {"512"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create bob = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodPost, "/admin/users/bob/limits", url.Values{
		"csrf_token":  {csrf},
		"ram_mb":      {"512"},
		"cpu_percent": {"100"},
		"disk_mb":     {"102401"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "disk harus 64-102400 MB") {
		t.Fatalf("disk di atas maksimum = %d", rec.Code)
	}
	bob, _ := env.store.UserByUsername(context.Background(), "bob")
	if bob.DiskMB != 512 || bob.RAMMB != 256 {
		t.Fatalf("limit tidak boleh berubah saat validasi gagal: %+v", bob)
	}
	if env.hosting.slices["bob"] != [3]int{256, 50, 512} {
		t.Fatalf("slice tidak boleh berubah saat validasi gagal: %v", env.hosting.slices)
	}
}

func TestAdminDeleteUser(t *testing.T) {
	env := newTestEnv(t)
	h := env.handler
	adminCookie := loginAs(t, h, "admin", "password123")
	csrf := pageCSRF(t, h, "/admin/users", adminCookie)
	rec := doRequest(h, http.MethodPost, "/admin/users", url.Values{
		"csrf_token":  {csrf},
		"username":    {"alice"},
		"password":    {"password123"},
		"ram_mb":      {"256"},
		"cpu_percent": {"50"},
		"disk_mb":     {"1024"},
	}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create alice = %d %s", rec.Code, rec.Body.String())
	}
	ctx := context.Background()
	alice, err := env.store.UserByUsername(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	addTestSite(t, env, alice, "blog", "static")
	if _, err := env.store.CreateDatabase(ctx, alice.ID, "toko", "cp_alice_toko"); err != nil {
		t.Fatal(err)
	}

	// Akun sendiri tidak bisa dihapus.
	csrf = pageCSRF(t, h, "/admin/users/admin", adminCookie)
	rec = doRequest(h, http.MethodPost, "/admin/users/admin/delete", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Tidak bisa menghapus akun sendiri.") {
		t.Fatalf("hapus akun sendiri = %d %s", rec.Code, rec.Body.String())
	}

	csrf = pageCSRF(t, h, "/admin/users/alice", adminCookie)
	rec = doRequest(h, http.MethodPost, "/admin/users/alice/delete", url.Values{"csrf_token": {csrf}}, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/users?deleted=1" {
		t.Fatalf("hapus alice = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if _, err := env.store.UserByUsername(ctx, "alice"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("user alice masih ada: %v", err)
	}
	if len(env.hosting.dropAllDBs) != 1 || env.hosting.dropAllDBs[0] != "alice" {
		t.Fatalf("database tidak dihapus: %v", env.hosting.dropAllDBs)
	}
	if len(env.hosting.droppedUsers) != 1 || env.hosting.droppedUsers[0] != "alice" {
		t.Fatalf("akun database tidak dihapus: %v", env.hosting.droppedUsers)
	}
	if len(env.hosting.removedUsers) != 1 || env.hosting.removedUsers[0] != "alice" {
		t.Fatalf("user sistem tidak dihapus: %v", env.hosting.removedUsers)
	}
	rec = doRequest(h, http.MethodGet, "/admin/users?deleted=1", nil, []*http.Cookie{adminCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "User berhasil dihapus.") {
		t.Fatalf("notice hapus user = %d", rec.Code)
	}
}
