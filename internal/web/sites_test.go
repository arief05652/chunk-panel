package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/store"
)

func createSiteUser(t *testing.T, env testEnv, username string) store.User {
	t.Helper()
	hash, err := auth.HashPassword("password123")
	if err != nil {
		t.Fatal(err)
	}
	user, err := env.store.CreateUser(context.Background(), username, hash, "user")
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func addTestSite(t *testing.T, env testEnv, user store.User, label, siteType string) store.Site {
	t.Helper()
	ctx := context.Background()
	docRoot := path.Join("sites", label)
	site, err := env.store.CreateSite(ctx, user.ID, label, siteType, docRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.files.Mkdir(user.Username, "sites"); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	if err := env.files.Mkdir(user.Username, docRoot); err != nil {
		t.Fatal(err)
	}
	return site
}

type siteFCGIRequest struct {
	params map[string]string
	body   string
}

func startSiteFCGI(t *testing.T, socket string, respond func(siteFCGIRequest) string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				req, err := readSiteFCGIRequest(c)
				if err != nil {
					return
				}
				out := []byte(respond(req))
				writeSiteFCGIRecord(c, 6, out)
				end := make([]byte, 8)
				writeSiteFCGIRecord(c, 3, end)
			}(conn)
		}
	}()
}

func readSiteFCGIRequest(r io.Reader) (siteFCGIRequest, error) {
	var paramsBuf, body bytes.Buffer
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return siteFCGIRequest{}, err
		}
		typ := hdr[1]
		clen := int(binary.BigEndian.Uint16(hdr[4:6]))
		pad := int(hdr[6])
		content := make([]byte, clen)
		if _, err := io.ReadFull(r, content); err != nil {
			return siteFCGIRequest{}, err
		}
		if pad > 0 {
			if _, err := io.CopyN(io.Discard, r, int64(pad)); err != nil {
				return siteFCGIRequest{}, err
			}
		}
		switch typ {
		case 4:
			if clen > 0 {
				paramsBuf.Write(content)
			}
		case 5:
			if clen == 0 {
				return siteFCGIRequest{params: decodeSiteFCGIParams(paramsBuf.Bytes()), body: body.String()}, nil
			}
			body.Write(content)
		}
	}
}

func decodeSiteFCGIParams(data []byte) map[string]string {
	out := map[string]string{}
	readLen := func() int {
		if len(data) == 0 {
			return 0
		}
		if data[0]&0x80 == 0 {
			n := int(data[0])
			data = data[1:]
			return n
		}
		n := int(binary.BigEndian.Uint32([]byte{data[0] & 0x7f, data[1], data[2], data[3]}))
		data = data[4:]
		return n
	}
	for len(data) > 0 {
		nl := readLen()
		vl := readLen()
		if nl+vl > len(data) {
			return out
		}
		name := string(data[:nl])
		data = data[nl:]
		value := string(data[:vl])
		data = data[vl:]
		out[name] = value
	}
	return out
}

func writeSiteFCGIRecord(w io.Writer, typ byte, content []byte) {
	for {
		chunk := content
		if len(chunk) > 65535 {
			chunk = chunk[:65535]
		}
		pad := (8 - len(chunk)%8) % 8
		hdr := []byte{1, typ, 0, 1, 0, 0, byte(pad), 0}
		binary.BigEndian.PutUint16(hdr[4:6], uint16(len(chunk)))
		_, _ = w.Write(hdr)
		_, _ = w.Write(chunk)
		if pad > 0 {
			_, _ = w.Write(make([]byte, pad))
		}
		if len(content) <= 65535 {
			return
		}
		content = content[65535:]
	}
}

func TestSiteManagementAndValidation(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	h := env.handler
	aliceCookie := loginAs(t, h, "alice", "password123")

	rec := doRequest(h, http.MethodGet, "/sites", nil, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Situs Web") || !strings.Contains(rec.Body.String(), "Belum ada situs") {
		t.Fatalf("GET /sites = %d %s", rec.Code, rec.Body.String())
	}
	csrf := extractCSRF(t, rec.Body.String())

	// Tanpa CSRF.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{"label": {"blog"}, "type": {"static"}}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /sites tanpa CSRF = %d", rec.Code)
	}
	// Label reserved, invalid, tipe invalid.
	for _, tc := range []struct {
		label, typ string
		status     int
		want       string
	}{
		{"panel", "static", http.StatusBadRequest, "reserved"},
		{"ab", "static", http.StatusBadRequest, "subdomain"},
		{"app", "python", http.StatusBadRequest, "Tipe site"},
	} {
		rec = doRequest(h, http.MethodPost, "/sites", url.Values{
			"csrf_token": {csrf}, "label": {tc.label}, "type": {tc.typ},
		}, []*http.Cookie{aliceCookie})
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("create %q/%q = %d, mau %d %q", tc.label, tc.typ, rec.Code, tc.status, tc.want)
		}
	}
	// DNS yang sudah ada ditolak.
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return true, nil }
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"dns"}, "type": {"static"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "record DNS") {
		t.Fatalf("DNS conflict = %d %s", rec.Code, rec.Body.String())
	}
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }

	// Buat site static.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"blog"}, "type": {"static"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/sites?created=1" {
		t.Fatalf("create static = %d %q %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	site, err := env.store.SiteByLabel(context.Background(), "blog")
	if err != nil || site.UserID != alice.ID || site.Type != "static" || site.DocRoot != "sites/blog" {
		t.Fatalf("site tersimpan salah: %+v err=%v", site, err)
	}
	if _, err := env.files.Stat("alice", "sites/blog"); err != nil {
		t.Fatalf("docroot tidak dibuat: %v", err)
	}
	rec = doRequest(h, http.MethodGet, "/sites?created=1", nil, []*http.Cookie{aliceCookie})
	body := rec.Body.String()
	for _, want := range []string{"Situs berhasil dibuat", "blog.chunk.my.id", "Static", "sites/blog"} {
		if !strings.Contains(body, want) {
			t.Errorf("halaman sites tidak memuat %q", want)
		}
	}
	// Duplikat.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"blog"}, "type": {"static"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "sudah dipakai") {
		t.Fatalf("duplikat = %d %s", rec.Code, rec.Body.String())
	}

	// Buat site PHP memanggil ApplyPHP dengan RAM user.
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"app"}, "type": {"php"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create php = %d %s", rec.Code, rec.Body.String())
	}
	if env.hosting.phpApplied["alice"] != 256 {
		t.Fatalf("ApplyPHP tidak dipanggil dengan RAM user: %v", env.hosting.phpApplied)
	}
	phpSite, err := env.store.SiteByLabel(context.Background(), "app")
	if err != nil || phpSite.Type != "php" {
		t.Fatalf("site php salah: %+v err=%v", phpSite, err)
	}

	// Gagal ApplyPHP -> rollback record dan docroot.
	env.hosting.failPHP = errors.New("php-fpm tidak ada")
	rec = doRequest(h, http.MethodPost, "/sites", url.Values{
		"csrf_token": {csrf}, "label": {"gagal"}, "type": {"php"},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Gagal menyiapkan PHP-FPM") {
		t.Fatalf("apply php gagal = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := env.store.SiteByLabel(context.Background(), "gagal"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("site gagal harus di-rollback: %v", err)
	}
	if _, err := env.files.Stat("alice", "sites/gagal"); err == nil {
		t.Fatal("docroot gagal harus dihapus")
	}
	env.hosting.failPHP = nil

	// Hapus site static.
	rec = doRequest(h, http.MethodPost, "/sites/delete", url.Values{
		"csrf_token": {csrf}, "id": {fmt.Sprint(site.ID)},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/sites?deleted=1" {
		t.Fatalf("delete static = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if _, err := env.store.SiteByLabel(context.Background(), "blog"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("site static masih ada: %v", err)
	}
	if _, err := env.files.Stat("alice", "sites/blog"); err == nil {
		t.Fatal("docroot static harus dihapus")
	}

	// User lain tidak bisa menghapus site orang lain.
	bob := createSiteUser(t, env, "bob")
	bobSite := addTestSite(t, env, bob, "bobs", "static")
	rec = doRequest(h, http.MethodPost, "/sites/delete", url.Values{
		"csrf_token": {csrf}, "id": {fmt.Sprint(bobSite.ID)},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("hapus site user lain = %d, mau 404", rec.Code)
	}
	if _, err := env.store.SiteByLabel(context.Background(), "bobs"); err != nil {
		t.Fatalf("site bob tidak boleh terhapus: %v", err)
	}

	// Hapus site PHP terakhir -> DisablePHP.
	rec = doRequest(h, http.MethodPost, "/sites/delete", url.Values{
		"csrf_token": {csrf}, "id": {fmt.Sprint(phpSite.ID)},
	}, []*http.Cookie{aliceCookie})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete php = %d %s", rec.Code, rec.Body.String())
	}
	if len(env.hosting.phpDisabled) != 1 || env.hosting.phpDisabled[0] != "alice" {
		t.Fatalf("DisablePHP tidak dipanggil: %v", env.hosting.phpDisabled)
	}

	// Tanpa login redirect.
	rec = doRequest(h, http.MethodGet, "/sites", nil, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("GET /sites tanpa login = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSiteHostRoutingStaticAndIsolation(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	alice := createSiteUser(t, env, "alice")
	bob := createSiteUser(t, env, "bob")
	addTestSite(t, env, alice, "blog", "static")
	addTestSite(t, env, bob, "bobsite", "static")
	if err := env.files.WriteText("alice", "sites/blog/index.html", "<h1>Blog Alice</h1>", 1024); err != nil {
		t.Fatal(err)
	}
	if err := env.files.WriteText("alice", "sites/blog/hello.txt", "halo alice", 1024); err != nil {
		t.Fatal(err)
	}
	if err := env.files.WriteText("alice", "sites/blog/evil.php", `<?php echo "rahasia"; ?>`, 1024); err != nil {
		t.Fatal(err)
	}
	if err := env.files.WriteText("bob", "sites/bobsite/index.html", "Rahasia Bob", 1024); err != nil {
		t.Fatal(err)
	}
	if err := env.files.WriteText("bob", "sites/bobsite/secret.txt", "secret bob", 1024); err != nil {
		t.Fatal(err)
	}
	// Symlink escape dari docroot Alice ke file Bob.
	linkPath := filepath.Join(env.server.cfg.HostingRoot, "alice", "sites", "blog", "link.txt")
	if err := os.Symlink(filepath.Join(env.server.cfg.HostingRoot, "bob", "sites", "bobsite", "secret.txt"), linkPath); err != nil {
		t.Fatal(err)
	}

	h := env.handler
	rec := doHostRequest(h, "blog.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Blog Alice") {
		t.Fatalf("GET blog / = %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q", ct)
	}
	rec = doHostRequest(h, "BLOG.chunk.my.id:8080", http.MethodGet, "/hello.txt", nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "halo alice" {
		t.Fatalf("GET hello = %d %q", rec.Code, rec.Body.String())
	}
	rec = doHostRequest(h, "blog.chunk.my.id", http.MethodGet, "/missing", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("file hilang = %d", rec.Code)
	}
	rec = doHostRequest(h, "blog.chunk.my.id", http.MethodPost, "/hello.txt", nil, nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST static = %d, mau 405", rec.Code)
	}
	// PHP tidak dieksekusi/disajikan sebagai source di site static.
	rec = doHostRequest(h, "blog.chunk.my.id", http.MethodGet, "/evil.php", nil, nil)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "rahasia") {
		t.Fatalf("static php = %d %s", rec.Code, rec.Body.String())
	}
	// Traversal dan symlink tidak boleh membaca file user lain.
	for _, target := range []string{"/%2e%2e/bobsite/secret.txt", "/link.txt"} {
		rec = doHostRequest(h, "blog.chunk.my.id", http.MethodGet, target, nil, nil)
		if strings.Contains(rec.Body.String(), "secret bob") {
			t.Fatalf("kebocoran lintas user lewat %s: %d %q", target, rec.Code, rec.Body.String())
		}
		if rec.Code == http.StatusOK {
			t.Fatalf("path %s harus ditolak, dapat 200", target)
		}
	}
	// Label tak terdaftar / reserved -> 404.
	for _, host := range []string{"tidakada.chunk.my.id", "portofolio.chunk.my.id", "panel.chunk.my.id"} {
		target := "/"
		if host == "panel.chunk.my.id" {
			target = "/login"
		}
		rec = doHostRequest(h, host, http.MethodGet, target, nil, nil)
		if host == "panel.chunk.my.id" {
			if rec.Code != http.StatusOK {
				t.Fatalf("panel host /login = %d", rec.Code)
			}
		} else if rec.Code != http.StatusNotFound {
			t.Fatalf("host %s = %d, mau 404", host, rec.Code)
		}
	}
	// Stop per situs hanya menonaktifkan situs itu, situs lain tetap jalan.
	addTestSite(t, env, alice, "toko", "static")
	if err := env.files.WriteText("alice", "sites/toko/index.html", "Toko Alice", 1024); err != nil {
		t.Fatal(err)
	}
	blog, err := env.store.SiteByLabel(context.Background(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.store.SetSiteEnabled(context.Background(), blog.ID, alice.ID, false); err != nil {
		t.Fatal(err)
	}
	rec = doHostRequest(h, "blog.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Situs sedang dihentikan") {
		t.Fatalf("site disabled = %d %s", rec.Code, rec.Body.String())
	}
	rec = doHostRequest(h, "toko.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Toko Alice") {
		t.Fatalf("site lain harus tetap jalan = %d %s", rec.Code, rec.Body.String())
	}
	if err := env.store.SetSiteEnabled(context.Background(), blog.ID, alice.ID, true); err != nil {
		t.Fatal(err)
	}
	rec = doHostRequest(h, "blog.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("site aktif kembali = %d", rec.Code)
	}
	// User disabled: situs tidak dilayani.
	if err := env.store.SetDisabled(context.Background(), "alice", true); err != nil {
		t.Fatal(err)
	}
	rec = doHostRequest(h, "blog.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("site user disabled = %d, mau 404", rec.Code)
	}
	if err := env.store.SetDisabled(context.Background(), "alice", false); err != nil {
		t.Fatal(err)
	}
}

func TestSitePHPFastCGIAndFallback(t *testing.T) {
	env := newTestEnv(t)
	env.server.dnsConflict = func(context.Context, string, string) (bool, error) { return false, nil }
	sockDir := t.TempDir()
	env.server.phpSocket = func(username, version string) string {
		if version == "" {
			return filepath.Join(sockDir, username+".sock")
		}
		return filepath.Join(sockDir, username+"-"+version+".sock")
	}

	alice := createSiteUser(t, env, "alice")
	bob := createSiteUser(t, env, "bob")
	carol := createSiteUser(t, env, "carol")
	addTestSite(t, env, alice, "app", "php")
	addTestSite(t, env, bob, "bobapp", "php")
	addTestSite(t, env, carol, "carolapp", "php")
	for _, file := range []string{"sites/app/index.php", "sites/app/about.php", "sites/bobapp/index.php", "sites/carolapp/index.php"} {
		user := "alice"
		switch {
		case strings.HasPrefix(file, "sites/bobapp"):
			user = "bob"
		case strings.HasPrefix(file, "sites/carolapp"):
			user = "carol"
		}
		if err := env.files.WriteText(user, file, "<?php echo 'ok';", 1024); err != nil {
			t.Fatal(err)
		}
	}

	respond := func(req siteFCGIRequest) string {
		if req.params["REQUEST_URI"] == "/notfound" {
			return "Status: 404 Not Found\r\nContent-Type: text/plain\r\n\r\ntidak ada"
		}
		body := fmt.Sprintf("method=%s uri=%s script=%s name=%s doc=%s path_info=%s query=%s body=%s",
			req.params["REQUEST_METHOD"], req.params["REQUEST_URI"], req.params["SCRIPT_FILENAME"],
			req.params["SCRIPT_NAME"], req.params["DOCUMENT_ROOT"], req.params["PATH_INFO"],
			req.params["QUERY_STRING"], req.body)
		return "Status: 200 OK\r\nContent-Type: text/plain\r\n\r\n" + body
	}
	startSiteFCGI(t, filepath.Join(sockDir, "alice.sock"), respond)
	startSiteFCGI(t, filepath.Join(sockDir, "bob.sock"), respond)

	root := env.server.cfg.HostingRoot
	h := env.handler
	rec := doHostRequest(h, "app.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET php / = %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"method=GET",
		"uri=/",
		"script=" + filepath.Join(root, "alice", "sites", "app", "index.php"),
		"name=/index.php",
		"doc=" + filepath.Join(root, "alice", "sites", "app"),
		"query=",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("respons PHP tidak memuat %q: %s", want, body)
		}
	}
	if strings.Contains(body, filepath.Join(root, "bob")) {
		t.Fatalf("PHP Alice tidak boleh menyentuh home Bob: %s", body)
	}

	// File PHP spesifik.
	rec = doHostRequest(h, "app.chunk.my.id", http.MethodGet, "/about.php", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "name=/about.php") {
		t.Fatalf("GET about.php = %d %s", rec.Code, rec.Body.String())
	}
	// Fallback ke index.php + PATH_INFO + query.
	rec = doHostRequest(h, "app.chunk.my.id", http.MethodGet, "/some/route?x=1", nil, nil)
	body = rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET fallback = %d %s", rec.Code, body)
	}
	for _, want := range []string{"name=/index.php", "path_info=/some/route", "query=x=1", "uri=/some/route?x=1", "script=" + filepath.Join(root, "alice", "sites", "app", "index.php")} {
		if !strings.Contains(body, want) {
			t.Errorf("fallback tidak memuat %q: %s", want, body)
		}
	}
	// Traversal di site PHP tetap fallback ke index.php milik Alice, bukan Bob.
	rec = doHostRequest(h, "app.chunk.my.id", http.MethodGet, "/%2e%2e/bobapp/index.php", nil, nil)
	body = rec.Body.String()
	if strings.Contains(body, filepath.Join(root, "bob")) {
		t.Fatalf("traversal PHP bocor ke Bob: %s", body)
	}
	if rec.Code != http.StatusOK || !strings.Contains(body, filepath.Join(root, "alice", "sites", "app", "index.php")) {
		t.Fatalf("traversal harus fallback ke index.php Alice: %d %s", rec.Code, body)
	}
	// POST body diteruskan.
	rec = doHostRequest(h, "app.chunk.my.id", http.MethodPost, "/", url.Values{"nama": {"alice"}}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "method=POST") || !strings.Contains(rec.Body.String(), "body=nama=alice") {
		t.Fatalf("POST PHP = %d %s", rec.Code, rec.Body.String())
	}
	// Status dari PHP diteruskan.
	rec = doHostRequest(h, "app.chunk.my.id", http.MethodGet, "/notfound", nil, nil)
	if rec.Code != http.StatusNotFound || rec.Body.String() != "tidak ada" {
		t.Fatalf("status PHP = %d %q", rec.Code, rec.Body.String())
	}
	// User Bob memakai home dan socket sendiri.
	rec = doHostRequest(h, "bobapp.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), filepath.Join(root, "bob", "sites", "bobapp", "index.php")) {
		t.Fatalf("PHP Bob = %d %s", rec.Code, rec.Body.String())
	}
	// Socket tidak ada -> 502.
	rec = doHostRequest(h, "carolapp.chunk.my.id", http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("socket tidak ada = %d, mau 502", rec.Code)
	}
}

// Pastikan response writer tracking tidak menulis header ganda saat FastCGI error.
func TestSitePHPTrackingWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	tw := &trackingWriter{ResponseWriter: rec}
	tw.WriteHeader(http.StatusCreated)
	tw.WriteHeader(http.StatusTeapot)
	if _, err := tw.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, mau 201", rec.Code)
	}
}
