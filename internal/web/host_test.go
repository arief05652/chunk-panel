package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arief05652/chunk-panel/internal/config"
)

func TestNormalizeHost(t *testing.T) {
	cases := map[string]string{
		"BLOG.Chunk.My.Id.":     "blog.chunk.my.id",
		"blog.chunk.my.id:8080": "blog.chunk.my.id",
		"  panel.chunk.my.id  ": "panel.chunk.my.id",
		"[::1]:8080":            "::1",
		"::1":                   "::1",
		"localhost:8080":        "localhost",
		"a.b.chunk.my.id.":      "a.b.chunk.my.id",
		"panel.chunk.my.id:443": "panel.chunk.my.id",
	}
	for raw, want := range cases {
		if got := normalizeHost(raw); got != want {
			t.Errorf("normalizeHost(%q) = %q, mau %q", raw, got, want)
		}
	}
}

func TestHostRoutingVariants(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	addTestSite(t, env, alice, "blog", "static")
	if err := env.files.WriteText("alice", "sites/blog/index.html", "hello blog", 1024); err != nil {
		t.Fatal(err)
	}
	h := env.handler

	for _, host := range []string{
		"panel.chunk.my.id",
		"PANEL.CHUNK.MY.ID:8080",
		"panel.chunk.my.id.",
		"localhost:8080",
		"127.0.0.1",
		"[::1]:8080",
	} {
		rec := doHostRequest(h, host, http.MethodGet, "/healthz", nil, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
			t.Errorf("host panel %q = %d %s", host, rec.Code, rec.Body.String())
		}
	}

	for _, host := range []string{"BLOG.chunk.my.id.", "blog.chunk.my.id:8080"} {
		rec := doHostRequest(h, host, http.MethodGet, "/", nil, nil)
		if rec.Code != http.StatusOK || rec.Body.String() != "hello blog" {
			t.Errorf("host site %q = %d %q", host, rec.Code, rec.Body.String())
		}
	}

	for _, host := range []string{
		"",
		"chunk.my.id",
		"a.b.chunk.my.id",
		"tidakada.chunk.my.id",
		"portofolio.chunk.my.id",
		"wirelab.chunk.my.id",
		"example.com",
		"panel.chunk.my.id.evil.com",
	} {
		rec := doHostRequest(h, host, http.MethodGet, "/", nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("host %q = %d, mau 404", host, rec.Code)
		}
	}
}

func TestReservedSubdomainFromConfig(t *testing.T) {
	env := newTestEnvWithConfig(t, func(cfg *config.Config) {
		cfg.ReservedSubdomains = map[string]bool{"existing": true}
	})
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	addTestSite(t, env, alice, "blog", "static")
	if err := env.files.WriteText("alice", "sites/blog/index.html", "hello blog", 1024); err != nil {
		t.Fatal(err)
	}
	rec := doHostRequest(env.handler, "existing.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("host reserved dari config = %d, mau 404", rec.Code)
	}
	rec = doHostRequest(env.handler, "blog.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello blog" {
		t.Fatalf("host site biasa = %d %q", rec.Code, rec.Body.String())
	}
}

func TestHTTPSForwardedProto(t *testing.T) {
	env := newTestEnv(t)
	req := httptest.NewRequest(http.MethodGet, "http://panel.chunk.my.id/login", nil)
	req.Host = "panel.chunk.my.id"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /login = %d", rec.Code)
	}
	foundSecure := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == csrfCookieName && c.Secure {
			foundSecure = true
		}
	}
	if !foundSecure {
		t.Fatalf("cookie CSRF harus Secure untuk X-Forwarded-Proto https: %v", rec.Result().Cookies())
	}

	req = httptest.NewRequest(http.MethodGet, "http://panel.chunk.my.id/login", nil)
	req.Host = "panel.chunk.my.id"
	rec = httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == csrfCookieName && c.Secure {
			t.Fatalf("cookie CSRF tanpa HTTPS tidak boleh Secure: %v", c)
		}
	}
}
