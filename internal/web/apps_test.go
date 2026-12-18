package web

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arief05652/chunk-panel/internal/config"
	"github.com/arief05652/chunk-panel/internal/store"
)

func TestAppManagementValidationAndLifecycle(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	h := env.handler
	cookie := loginAs(t, h, "alice", "password123")

	rec := doRequest(h, http.MethodGet, "/apps", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Aplikasi") || !strings.Contains(rec.Body.String(), "Belum ada aplikasi") {
		t.Fatalf("GET /apps = %d %s", rec.Code, rec.Body.String())
	}
	csrf := extractCSRF(t, rec.Body.String())

	rec = doRequest(h, http.MethodPost, "/apps", url.Values{"label": {"toko"}, "command": {"node server.js"}}, []*http.Cookie{cookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /apps tanpa CSRF = %d", rec.Code)
	}

	for _, tc := range []struct {
		label, workdir, command, want string
		status                        int
	}{
		{"panel", "", "node server.js", "reserved", http.StatusBadRequest},
		{"toko", "apps/tidakada", "node server.js", "tidak ditemukan", http.StatusBadRequest},
		{"toko", "", "  ", "start command", http.StatusBadRequest},
	} {
		rec = doRequest(h, http.MethodPost, "/apps", url.Values{
			"csrf_token": {csrf}, "label": {tc.label}, "workdir": {tc.workdir}, "command": {tc.command},
		}, []*http.Cookie{cookie})
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("create %q/%q/%q = %d, mau %d %q", tc.label, tc.workdir, tc.command, rec.Code, tc.status, tc.want)
		}
	}

	// Buat app dengan workdir default apps/<label>.
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"toko"}, "workdir": {""}, "command": {"node server.js"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/apps?created=1" {
		t.Fatalf("create app = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	ctx := context.Background()
	site, err := env.store.SiteByLabel(ctx, "toko")
	if err != nil || site.Type != "app" || site.UserID != alice.ID {
		t.Fatalf("site app salah: %+v err=%v", site, err)
	}
	app, err := env.store.AppBySiteID(ctx, site.ID)
	if err != nil || app.Workdir != "apps/toko" || app.Command != "node server.js" || app.Port < 30000 || app.Port > 39999 {
		t.Fatalf("app tersimpan salah: %+v err=%v", app, err)
	}
	if fi, err := env.files.Stat("alice", "apps/toko"); err != nil || !fi.IsDir() {
		t.Fatalf("workdir default tidak dibuat: %v %v", fi, err)
	}
	call := env.hosting.appsApplied["alice/toko"]
	if call.workdir != "apps/toko" || call.command != "node server.js" || call.port != app.Port {
		t.Fatalf("ApplyApp tidak dipanggil dengan benar: %+v", call)
	}

	rec = doRequest(h, http.MethodGet, "/apps?created=1", nil, []*http.Cookie{cookie})
	body := rec.Body.String()
	for _, want := range []string{"toko.chunk.my.id", "apps/toko", "node server.js", strconv.Itoa(app.Port), "Aktif", "Aplikasi berhasil dibuat"} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman apps tidak memuat %q", want)
		}
	}
	// App tidak tampil di /sites.
	rec = doRequest(h, http.MethodGet, "/sites", nil, []*http.Cookie{cookie})
	if strings.Contains(rec.Body.String(), "toko.chunk.my.id") {
		t.Fatal("app tidak boleh tampil di halaman /sites")
	}

	// Duplikat label.
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"toko"}, "command": {"node lain.js"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "sudah dipakai") {
		t.Fatalf("duplikat app = %d %s", rec.Code, rec.Body.String())
	}

	// App kedua memakai workdir yang sudah ada dan port berbeda.
	if err := env.files.Mkdir("alice", "apps/dua"); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"dua"}, "workdir": {"apps/dua"}, "command": {"python3 app.py"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create app kedua = %d %s", rec.Code, rec.Body.String())
	}
	site2, err := env.store.SiteByLabel(ctx, "dua")
	if err != nil {
		t.Fatal(err)
	}
	app2, err := env.store.AppBySiteID(ctx, site2.ID)
	if err != nil || app2.Port == app.Port {
		t.Fatalf("port app kedua salah: %+v err=%v", app2, err)
	}

	// Gagal ApplyApp -> rollback site, app, dan workdir default.
	env.hosting.failApp = errors.New("unit gagal")
	rec = doRequest(h, http.MethodPost, "/apps", url.Values{
		"csrf_token": {csrf}, "label": {"gagal"}, "command": {"node gagal.js"},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Gagal menyiapkan aplikasi") {
		t.Fatalf("apply app gagal = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := env.store.SiteByLabel(ctx, "gagal"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("site gagal harus di-rollback: %v", err)
	}
	if _, err := env.files.Stat("alice", "apps/gagal"); err == nil {
		t.Fatal("workdir gagal harus dihapus")
	}
	env.hosting.failApp = nil

	// Kontrol start/stop/restart.
	for _, tc := range []struct {
		action, query, wantAction, wantStatus string
	}{
		{"stop", "/apps?stopped=1", "stop:alice/toko", "inactive"},
		{"start", "/apps?started=1", "start:alice/toko", "active"},
		{"restart", "/apps?restarted=1", "restart:alice/toko", "active"},
	} {
		rec = doRequest(h, http.MethodPost, "/apps/"+tc.action, url.Values{
			"csrf_token": {csrf}, "id": {fmt.Sprint(app.ID)},
		}, []*http.Cookie{cookie})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != tc.query {
			t.Fatalf("%s app = %d %q %s", tc.action, rec.Code, rec.Header().Get("Location"), rec.Body.String())
		}
		if got := env.hosting.appActions[len(env.hosting.appActions)-1]; got != tc.wantAction {
			t.Fatalf("aksi hosting = %q, mau %q", got, tc.wantAction)
		}
		saved, err := env.store.AppByID(ctx, app.ID)
		if err != nil || saved.Status != tc.wantStatus {
			t.Fatalf("status DB = %+v, %v; mau %q", saved, err, tc.wantStatus)
		}
	}

	env.hosting.failAppAction = errors.New("systemctl error")
	rec = doRequest(h, http.MethodPost, "/apps/start", url.Values{
		"csrf_token": {csrf}, "id": {fmt.Sprint(app.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Gagal menjalankan aplikasi") {
		t.Fatalf("start gagal = %d %s", rec.Code, rec.Body.String())
	}
	env.hosting.failAppAction = nil

	// Log.
	if env.hosting.appLogs == nil {
		env.hosting.appLogs = map[string]string{}
	}
	env.hosting.appLogs["alice/toko"] = "server siap di port"
	rec = doRequest(h, http.MethodGet, "/apps/logs?id="+fmt.Sprint(app.ID), nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Log toko") || !strings.Contains(rec.Body.String(), "server siap di port") {
		t.Fatalf("GET logs = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, http.MethodGet, "/apps/logs", nil, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET logs tanpa id = %d, mau 400", rec.Code)
	}

	// IDOR: Bob tidak bisa melihat, mengontrol, atau menghapus app Alice.
	createSiteUser(t, env, "bob")
	bobCookie := loginAs(t, h, "bob", "password123")
	bobCSRF := pageCSRF(t, h, "/apps", bobCookie)
	rec = doRequest(h, http.MethodGet, "/apps/logs?id="+fmt.Sprint(app.ID), nil, []*http.Cookie{bobCookie})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bob baca log alice = %d, mau 404", rec.Code)
	}
	for _, target := range []string{"/apps/start", "/apps/stop", "/apps/restart", "/apps/delete"} {
		rec = doRequest(h, http.MethodPost, target, url.Values{
			"csrf_token": {bobCSRF}, "id": {fmt.Sprint(app.ID)},
		}, []*http.Cookie{bobCookie})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("bob POST %s = %d, mau 404", target, rec.Code)
		}
	}
	rec = doRequest(h, http.MethodGet, "/apps", nil, []*http.Cookie{bobCookie})
	if strings.Contains(rec.Body.String(), "toko.chunk.my.id") {
		t.Fatal("bob tidak boleh melihat app alice")
	}

	// Hapus lewat /sites ditolak untuk app.
	rec = doRequest(h, http.MethodPost, "/sites/delete", url.Values{
		"csrf_token": {csrf}, "id": {fmt.Sprint(site.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("hapus app lewat /sites = %d, mau 400", rec.Code)
	}
	if _, err := env.store.SiteByLabel(ctx, "toko"); err != nil {
		t.Fatalf("app tidak boleh terhapus lewat /sites: %v", err)
	}

	// Hapus app: stop service, hapus record, file workdir tetap.
	rec = doRequest(h, http.MethodPost, "/apps/delete", url.Values{
		"csrf_token": {csrf}, "id": {fmt.Sprint(app.ID)},
	}, []*http.Cookie{cookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/apps?deleted=1" {
		t.Fatalf("delete app = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if _, err := env.store.SiteByLabel(ctx, "toko"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("app masih ada: %v", err)
	}
	if fi, err := env.files.Stat("alice", "apps/toko"); err != nil || !fi.IsDir() {
		t.Fatalf("workdir app harus tetap disimpan: %v %v", fi, err)
	}
	if got := env.hosting.appActions[len(env.hosting.appActions)-1]; got != "disable:alice/toko" {
		t.Fatalf("DisableApp tidak dipanggil saat delete: %q", got)
	}

	rec = doRequest(h, http.MethodGet, "/apps", nil, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("GET /apps tanpa login = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAppPortAllocationRange(t *testing.T) {
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.PortMin = 30000
		cfg.PortMax = 30001
	})
	alice := createSiteUser(t, env, "alice")
	ctx := context.Background()
	first, err := env.store.CreateApp(ctx, alice.ID, "satu", "apps/satu", "node satu.js", 30000, 30001)
	if err != nil || first.Port != 30000 {
		t.Fatalf("app pertama = %+v, %v", first, err)
	}
	second, err := env.store.CreateApp(ctx, alice.ID, "dua", "apps/dua", "node dua.js", 30000, 30001)
	if err != nil || second.Port != 30001 {
		t.Fatalf("app kedua = %+v, %v", second, err)
	}
	if _, err := env.store.CreateApp(ctx, alice.ID, "tiga", "apps/tiga", "node tiga.js", 30000, 30001); !errors.Is(err, store.ErrNoPort) {
		t.Fatalf("port habis = %v, mau ErrNoPort", err)
	}
	if err := env.store.DeleteSite(ctx, first.SiteID, alice.ID); err != nil {
		t.Fatal(err)
	}
	third, err := env.store.CreateApp(ctx, alice.ID, "tiga", "apps/tiga", "node tiga.js", 30000, 30001)
	if err != nil || third.Port != 30000 {
		t.Fatalf("port harus dipakai ulang setelah app dihapus: %+v, %v", third, err)
	}
}

func TestAppHostProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "host=%s uri=%s body=%s", r.Host, r.URL.RequestURI(), string(body))
	}))
	defer upstream.Close()
	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.PortMin = port
		cfg.PortMax = port
	})
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	if _, err := env.store.CreateApp(context.Background(), alice.ID, "webapp", "apps/webapp", "node server.js", port, port); err != nil {
		t.Fatal(err)
	}
	h := env.handler

	rec := doHostRequest(h, "webapp.chunk.my.id", http.MethodGet, "/hello?x=1", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "host=webapp.chunk.my.id") || !strings.Contains(rec.Body.String(), "uri=/hello?x=1") {
		t.Fatalf("proxy GET = %d %s", rec.Code, rec.Body.String())
	}
	rec = doHostRequest(h, "webapp.chunk.my.id", http.MethodPost, "/submit", url.Values{"nama": {"alice"}}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "body=nama=alice") {
		t.Fatalf("proxy POST = %d %s", rec.Code, rec.Body.String())
	}
	for _, host := range []string{"tidakada.chunk.my.id", "portofolio.chunk.my.id"} {
		rec = doHostRequest(h, host, http.MethodGet, "/", nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("host %s = %d, mau 404", host, rec.Code)
		}
	}
	if err := env.store.SetDisabled(context.Background(), "alice", true); err != nil {
		t.Fatal(err)
	}
	rec = doHostRequest(h, "webapp.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("app user disabled = %d, mau 404", rec.Code)
	}
}

func TestAppDeadReturns502(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.PortMin = port
		cfg.PortMax = port
	})
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	if _, err := env.store.CreateApp(context.Background(), alice.ID, "mati", "apps/mati", "node mati.js", port, port); err != nil {
		t.Fatal(err)
	}
	rec := doHostRequest(env.handler, "mati.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("app mati = %d, mau 502", rec.Code)
	}
}

func TestAppReverseProxyWebSocket(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "bukan websocket", http.StatusBadRequest)
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = rw.Flush()
		_, _ = conn.Write([]byte("hello"))
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	_, portStr, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(portStr)

	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.PortMin = port
		cfg.PortMax = port
	})
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	if _, err := env.store.CreateApp(context.Background(), alice.ID, "wsapp", "apps/wsapp", "node ws.js", port, port); err != nil {
		t.Fatal(err)
	}
	panel := httptest.NewServer(env.handler)
	defer panel.Close()
	pu, _ := url.Parse(panel.URL)

	conn, err := net.DialTimeout("tcp", pu.Host, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = fmt.Fprintf(conn, "GET /ws HTTP/1.1\r\nHost: wsapp.chunk.my.id\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols || !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") {
		t.Fatalf("upgrade websocket = %d %q", resp.StatusCode, resp.Header.Get("Upgrade"))
	}
	data := make([]byte, 5)
	if _, err := io.ReadFull(br, data); err != nil {
		t.Fatalf("baca data websocket: %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("data websocket = %q, mau hello", data)
	}
}

func TestAppProxyNodeAndPython(t *testing.T) {
	const pythonScript = `import os
from http.server import BaseHTTPRequestHandler, HTTPServer
class H(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"python-ok")
    def log_message(self, *args):
        pass
HTTPServer((os.environ["HOST"], int(os.environ["PORT"])), H).serve_forever()
`
	const nodeScript = `const http = require("http");
http.createServer((req, res) => res.end("node-ok")).listen(Number(process.env.PORT), process.env.HOST);
`
	cases := []struct {
		name, bin, script, want string
	}{
		{"node", "node", nodeScript, "node-ok"},
		{"python", "python3", pythonScript, "python-ok"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := exec.LookPath(tc.bin); err != nil {
				t.Skipf("%s tidak tersedia: %v", tc.bin, err)
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port := ln.Addr().(*net.TCPAddr).Port
			_ = ln.Close()

			env := newTestEnvWithConfig(t, func(cfg *config.Config) {
				cfg.PortMin = port
				cfg.PortMax = port
			})
			env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
			alice := createSiteUser(t, env, "alice")
			if _, err := env.store.CreateApp(context.Background(), alice.ID, "rt", "apps/rt", tc.bin, port, port); err != nil {
				t.Fatal(err)
			}

			cmd := exec.Command(tc.bin, "-e", tc.script)
			if tc.bin == "python3" {
				cmd = exec.Command(tc.bin, "-c", tc.script)
			}
			cmd.Env = append(os.Environ(), "PORT="+strconv.Itoa(port), "HOST=127.0.0.1")
			cmd.Stdout = io.Discard
			cmd.Stderr = io.Discard
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			})

			client := &http.Client{Timeout: 500 * time.Millisecond}
			deadline := time.Now().Add(5 * time.Second)
			for {
				resp, err := client.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/")
				if err == nil {
					_ = resp.Body.Close()
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("runtime %s tidak siap: %v", tc.bin, err)
				}
				time.Sleep(50 * time.Millisecond)
			}

			rec := doHostRequest(env.handler, "rt.chunk.my.id", http.MethodGet, "/", nil, nil)
			if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
				t.Fatalf("proxy %s = %d %q, mau 200 %q", tc.bin, rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}
