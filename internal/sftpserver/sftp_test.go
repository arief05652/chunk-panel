package sftpserver

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	psftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/config"
	"github.com/arief05652/chunk-panel/internal/db"
	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/store"
)

type sftpTestEnv struct {
	addr        string
	hostingRoot string
	dataDir     string
	store       *store.Store
	db          *sql.DB
	files       *files.Manager
	srv         *Server
	cancel      context.CancelFunc
	done        chan error
}

func newSFTPTestEnv(t *testing.T, diskMB map[string]int, disabled ...string) sftpTestEnv {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = filepath.Join(dir, "data")
	cfg.HostingRoot = filepath.Join(dir, "hosting")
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
	for _, name := range []string{"alice", "bob", "carol"} {
		if _, err := st.CreateUser(context.Background(), name, hash, "user"); err != nil {
			t.Fatal(err)
		}
	}
	for name, mb := range diskMB {
		if _, err := database.Exec(`UPDATE users SET disk_mb = ? WHERE username = ?`, mb, name); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range disabled {
		if err := st.SetDisabled(context.Background(), name, true); err != nil {
			t.Fatal(err)
		}
	}
	fm := files.NewManager(cfg.HostingRoot, func(string) (int, int, error) {
		return os.Getuid(), os.Getgid(), nil
	})
	srv, err := New(cfg.DataDir, st, fm)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	env := sftpTestEnv{
		addr:        ln.Addr().String(),
		hostingRoot: cfg.HostingRoot,
		dataDir:     cfg.DataDir,
		store:       st,
		db:          database,
		files:       fm,
		srv:         srv,
		cancel:      cancel,
		done:        done,
	}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("SFTP server tidak berhenti")
		}
	})
	return env
}

func dialSFTP(t *testing.T, addr, username, password string) (*ssh.Client, error) {
	t.Helper()
	cfg := &ssh.ClientConfig{
		User:            username,
		Auth:            []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	}
	return ssh.Dial("tcp", addr, cfg)
}

func TestHostKeyCreatedAndReused(t *testing.T) {
	dir := t.TempDir()
	signer1, err := LoadOrCreateHostKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, hostKeyFilename)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode host key = %o, mau 600", info.Mode().Perm())
	}
	signer2, err := LoadOrCreateHostKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(ssh.MarshalAuthorizedKey(signer1.PublicKey())) != string(ssh.MarshalAuthorizedKey(signer2.PublicKey())) {
		t.Fatal("host key berubah saat dimuat ulang")
	}
}

func TestSFTPAuthAndDisabledUser(t *testing.T) {
	env := newSFTPTestEnv(t, nil, "carol")

	sshConn, err := dialSFTP(t, env.addr, "alice", "password123")
	if err != nil {
		t.Fatalf("login alice gagal: %v", err)
	}
	sshConn.Close()

	if _, err := dialSFTP(t, env.addr, "alice", "salahpassword"); err == nil {
		t.Fatal("password salah harus ditolak")
	}
	if _, err := dialSFTP(t, env.addr, "carol", "password123"); err == nil {
		t.Fatal("user disabled harus ditolak")
	}
}

func TestSFTPFileOperations(t *testing.T) {
	env := newSFTPTestEnv(t, nil)
	sshConn, err := dialSFTP(t, env.addr, "alice", "password123")
	if err != nil {
		t.Fatalf("login gagal: %v", err)
	}
	defer sshConn.Close()
	client, err := psftp.NewClient(sshConn)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	f, err := client.Create("/hello.txt")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := f.Write([]byte("halo sftp")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rf, err := client.Open("/hello.txt")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	data, err := io.ReadAll(rf)
	rf.Close()
	if err != nil || string(data) != "halo sftp" {
		t.Fatalf("baca = %q, %v", data, err)
	}
	onDisk, err := os.ReadFile(filepath.Join(env.hostingRoot, "alice", "hello.txt"))
	if err != nil || string(onDisk) != "halo sftp" {
		t.Fatalf("file di disk = %q, %v", onDisk, err)
	}

	if err := client.Mkdir("/dir"); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := client.Rename("/hello.txt", "/dir/moved.txt"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	entries, err := client.ReadDir("/dir")
	if err != nil || len(entries) != 1 || entries[0].Name() != "moved.txt" {
		t.Fatalf("ReadDir = %+v, %v", entries, err)
	}
	if st, ok := entries[0].Sys().(*psftp.FileStat); !ok || st.UID != uint32(os.Getuid()) || st.GID != uint32(os.Getgid()) {
		t.Fatalf("ReadDir UID/GID = %#v, mau %d/%d", entries[0].Sys(), os.Getuid(), os.Getgid())
	}
	info, err := client.Stat("/dir/moved.txt")
	if err != nil || info.Size() != int64(len("halo sftp")) {
		t.Fatalf("Stat = %+v, %v", info, err)
	}
	if err := client.Chmod("/dir/moved.txt", 0o600); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	if info, err = client.Stat("/dir/moved.txt"); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode setelah chmod = %v, %v", info.Mode(), err)
	}
	if err := client.Truncate("/dir/moved.txt", 4); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	rf, err = client.Open("/dir/moved.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ = io.ReadAll(rf)
	rf.Close()
	if string(data) != "halo" {
		t.Fatalf("isi setelah truncate = %q", data)
	}
	rw, err := client.OpenFile("/rw.txt", os.O_RDWR|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		t.Fatalf("OpenFile RDWR: %v", err)
	}
	if _, err := rw.Write([]byte("abcdef")); err != nil {
		t.Fatalf("Write RDWR: %v", err)
	}
	if _, err := rw.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	data, err = io.ReadAll(rw)
	rw.Close()
	if err != nil || string(data) != "abcdef" {
		t.Fatalf("Read RDWR = %q, %v", data, err)
	}
	if err := client.Remove("/rw.txt"); err != nil {
		t.Fatalf("Remove rw: %v", err)
	}
	if err := client.Remove("/dir/moved.txt"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := client.RemoveDirectory("/dir"); err != nil {
		t.Fatalf("RemoveDirectory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.hostingRoot, "alice", "dir")); !os.IsNotExist(err) {
		t.Fatalf("dir masih ada: %v", err)
	}
}

func TestSFTPJailAndCrossUser(t *testing.T) {
	env := newSFTPTestEnv(t, nil)
	aliceHome := filepath.Join(env.hostingRoot, "alice")
	outside := filepath.Join(t.TempDir(), "rahasia.txt")
	if err := os.WriteFile(outside, []byte("rahasia"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(aliceHome, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(aliceHome, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	aliceSSH, err := dialSFTP(t, env.addr, "alice", "password123")
	if err != nil {
		t.Fatal(err)
	}
	defer aliceSSH.Close()
	alice, err := psftp.NewClient(aliceSSH)
	if err != nil {
		t.Fatal(err)
	}
	defer alice.Close()
	if _, err := alice.Open("/escape.txt"); err == nil {
		t.Fatal("symlink keluar home harus ditolak")
	}

	bobSSH, err := dialSFTP(t, env.addr, "bob", "password123")
	if err != nil {
		t.Fatal(err)
	}
	defer bobSSH.Close()
	bob, err := psftp.NewClient(bobSSH)
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	bf, err := bob.Create("/bob.txt")
	if err != nil {
		t.Fatal(err)
	}
	bf.Write([]byte("punya bob"))
	bf.Close()

	if _, err := alice.Stat("/../bob/bob.txt"); err == nil {
		t.Fatal("akses lintas user lewat traversal harus gagal")
	}
	if _, err := alice.Stat("/bob/bob.txt"); err == nil {
		t.Fatal("file bob tidak boleh terlihat di home alice")
	}
	rf, err := bob.Open("/bob.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(rf)
	rf.Close()
	if string(data) != "punya bob" {
		t.Fatalf("isi file bob = %q", data)
	}
}

func TestSFTPOnlySubsystem(t *testing.T) {
	env := newSFTPTestEnv(t, nil)
	sshConn, err := dialSFTP(t, env.addr, "alice", "password123")
	if err != nil {
		t.Fatal(err)
	}
	defer sshConn.Close()
	session, err := sshConn.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := session.Run("id"); err == nil {
		t.Fatal("exec shell harus ditolak")
	}
}

func TestSFTPQuota(t *testing.T) {
	env := newSFTPTestEnv(t, map[string]int{"alice": 1})
	sshConn, err := dialSFTP(t, env.addr, "alice", "password123")
	if err != nil {
		t.Fatal(err)
	}
	defer sshConn.Close()
	client, err := psftp.NewClient(sshConn)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	f, err := client.Create("/besar.bin")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write([]byte(strings.Repeat("x", 2<<20)))
	f.Close()
	if err == nil {
		t.Fatal("tulis melebihi kuota harus gagal")
	}
}

func TestLoginLimiterPerIPAndUsername(t *testing.T) {
	l := newLoginLimiter(2, time.Minute)
	if !l.Allow("1.1.1.1", "alice") {
		t.Fatal("awal harus allow")
	}
	l.Fail("1.1.1.1", "alice")
	l.Fail("1.1.1.1", "alice")
	if l.Allow("1.1.1.1", "alice") {
		t.Fatal("harus terblokir untuk IP+username")
	}
	if l.Allow("2.2.2.2", "alice") {
		t.Fatal("username sama dari IP lain harus terblokir")
	}
	if l.Allow("1.1.1.1", "bob") {
		t.Fatal("IP sama dengan username lain harus terblokir")
	}
	if !l.Allow("2.2.2.2", "bob") {
		t.Fatal("IP dan username berbeda harus allow")
	}
	l.Success("2.2.2.2", "alice")
	if !l.Allow("2.2.2.2", "alice") {
		t.Fatal("username sukses harus reset blokir username")
	}
}

func TestSFTPRateLimitConnection(t *testing.T) {
	env := newSFTPTestEnv(t, nil)
	env.srv.limiter = newLoginLimiter(2, time.Minute)
	for i := 0; i < 2; i++ {
		if _, err := dialSFTP(t, env.addr, "alice", "salahpassword"); err == nil {
			t.Fatal("password salah harus gagal")
		}
	}
	_, err := dialSFTP(t, env.addr, "alice", "password123")
	if err == nil {
		t.Fatal("setelah rate limit, password benar harus tetap ditolak sementara")
	}
	var authErr *ssh.ServerAuthError
	if !errors.As(err, &authErr) && !strings.Contains(err.Error(), "unable to authenticate") {
		t.Logf("error rate limit: %v", err)
	}
}

func TestDisconnectUserClosesActiveSFTP(t *testing.T) {
	env := newSFTPTestEnv(t, nil)
	sshConn, err := dialSFTP(t, env.addr, "alice", "password123")
	if err != nil {
		t.Fatalf("login gagal: %v", err)
	}
	defer sshConn.Close()
	client, err := psftp.NewClient(sshConn)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Getwd(); err != nil {
		t.Fatalf("Getwd awal: %v", err)
	}
	env.srv.DisconnectUser("alice")
	done := make(chan error, 1)
	go func() {
		_, err := client.Getwd()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("koneksi SFTP user yang diputus harus gagal")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("koneksi SFTP tidak tertutup setelah DisconnectUser")
	}
}
