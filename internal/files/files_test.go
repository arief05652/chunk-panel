package files

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "hosting")
	owner := func(string) (int, int, error) {
		return os.Getuid(), os.Getgid(), nil
	}
	return NewManager(root, owner), root
}

func TestCleanPathAndName(t *testing.T) {
	for _, bad := range []string{"../x", "a/../../x", "/../x", "a/../b", "x\x00y"} {
		if _, err := CleanPath(bad); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("CleanPath(%q) err = %v, mau ErrInvalidPath", bad, err)
		}
	}
	for input, want := range map[string]string{
		"":      ".",
		"/":     ".",
		"foo":   "foo",
		"/foo":  "foo",
		"a//b":  "a/b",
		"a/./b": "a/b",
		"/a/b/": "a/b",
	} {
		got, err := CleanPath(input)
		if err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q, %v; mau %q", input, got, err, want)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", "a\\b", "x\x00y"} {
		if err := ValidateName(bad); !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateName(%q) err = %v", bad, err)
		}
	}
	if err := ValidateName("index.html"); err != nil {
		t.Errorf("ValidateName valid gagal: %v", err)
	}
}

func TestBasicFileOperations(t *testing.T) {
	m, root := newTestManager(t)
	if err := m.Mkdir("alice", "public"); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := m.Mkdir("alice", "public/css"); err != nil {
		t.Fatalf("Mkdir nested: %v", err)
	}
	if err := m.WriteText("alice", "public/index.html", "<h1>Halo</h1>", 1); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	got, err := m.ReadText("alice", "/public/index.html")
	if err != nil || got != "<h1>Halo</h1>" {
		t.Fatalf("ReadText = %q, %v", got, err)
	}
	entries, err := m.List("alice", ".")
	if err != nil || len(entries) != 1 || entries[0].Name != "public" || !entries[0].IsDir {
		t.Fatalf("List = %+v, %v", entries, err)
	}
	entries, err = m.List("alice", "public")
	if err != nil || len(entries) != 2 || entries[0].Name != "css" || entries[1].Name != "index.html" {
		t.Fatalf("List public = %+v, %v", entries, err)
	}
	if err := m.Rename("alice", "public/index.html", "public/home.html"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := m.ReadText("alice", "public/index.html"); !os.IsNotExist(err) {
		t.Fatalf("file lama masih ada: %v", err)
	}
	if err := m.Chmod("alice", "public/home.html", 0o600); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	info, err := m.Stat("alice", "public/home.html")
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", info, err)
	}
	if err := m.Remove("alice", "public", false); err == nil {
		t.Fatal("Remove non-recursive direktori tidak kosong harus gagal")
	}
	if err := m.Remove("alice", "public", true); err != nil {
		t.Fatalf("Remove recursive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "alice", "public")); !os.IsNotExist(err) {
		t.Fatalf("direktori masih ada: %v", err)
	}
	if err := m.Remove("alice", ".", true); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("hapus root err = %v", err)
	}
}

func TestUploadAndOpenRead(t *testing.T) {
	m, _ := newTestManager(t)
	target, err := m.Upload("alice", ".", "catatan.txt", strings.NewReader("isi upload"), 1)
	if err != nil || target != "catatan.txt" {
		t.Fatalf("Upload = %q, %v", target, err)
	}
	f, err := m.OpenRead("alice", "catatan.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	data, _ := io.ReadAll(f)
	if string(data) != "isi upload" {
		t.Fatalf("isi = %q", data)
	}
	if _, err := m.Upload("alice", ".", "../evil.txt", strings.NewReader("x"), 1); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("upload nama traversal err = %v", err)
	}
	m.maxUploadBytes = 8
	if _, err := m.Upload("alice", ".", "besar.txt", strings.NewReader("123456789"), 1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("upload terlalu besar err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.hostingRoot, "alice", "besar.txt")); !os.IsNotExist(err) {
		t.Fatalf("file gagal upload masih ada: %v", err)
	}
}

func TestCreateFile(t *testing.T) {
	m, root := newTestManager(t)
	if err := m.Mkdir("alice", "site"); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateFile("alice", "site/index.html", 1); err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	info, err := os.Stat(filepath.Join(root, "alice", "site", "index.html"))
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Fatalf("file baru = %v, %v", info, err)
	}
	if err := m.CreateFile("alice", "site/index.html", 1); !errors.Is(err, os.ErrExist) {
		t.Fatalf("CreateFile duplikat err = %v, mau os.ErrExist", err)
	}
	if err := m.CreateFile("alice", "site", 1); !errors.Is(err, os.ErrExist) {
		t.Fatalf("CreateFile folder err = %v, mau os.ErrExist", err)
	}
	if err := m.CreateFile("alice", ".", 1); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("CreateFile root err = %v, mau ErrInvalidPath", err)
	}
	if err := m.WriteText("alice", "isi.txt", "x", 1); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateFile("alice", "baru.txt", 0); !errors.Is(err, ErrQuota) {
		t.Fatalf("CreateFile kuota err = %v, mau ErrQuota", err)
	}
}

func TestUsageAndQuotaIncludeExtraUsage(t *testing.T) {
	m, _ := newTestManager(t)
	m.SetExtraUsage(func(string) (int64, error) { return 600 * 1024, nil })
	if err := m.WriteText("alice", "a.txt", strings.Repeat("a", 500*1024), 1); !errors.Is(err, ErrQuota) {
		t.Fatalf("tulis dengan extra usage err = %v, mau ErrQuota", err)
	}
	if err := m.WriteText("alice", "a.txt", strings.Repeat("a", 100*1024), 1); err != nil {
		t.Fatalf("tulis dalam kuota: %v", err)
	}
	usage, err := m.Usage("alice")
	if err != nil || usage != 700*1024 {
		t.Fatalf("Usage = %d, %v; mau %d", usage, err, 700*1024)
	}
	m.SetExtraUsage(func(string) (int64, error) { return 0, errors.New("database mati") })
	if _, err := m.Usage("alice"); err == nil {
		t.Fatal("error extra usage harus diteruskan")
	}
}

func TestTextLimitAndQuota(t *testing.T) {
	m, _ := newTestManager(t)
	big := strings.Repeat("a", int(MaxTextBytes)+1)
	if err := m.WriteText("alice", "big.txt", big, 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("WriteText besar err = %v", err)
	}
	if err := m.WriteText("alice", "bin.dat", "a\x00b", 10); err != nil {
		t.Fatalf("WriteText biner tersimpan: %v", err)
	}
	if _, err := m.ReadText("alice", "bin.dat"); !errors.Is(err, ErrBinary) {
		t.Fatalf("ReadText biner err = %v", err)
	}
	half := strings.Repeat("b", 600*1024)
	if err := m.WriteText("alice", "satu.txt", half, 1); err != nil {
		t.Fatalf("tulis pertama: %v", err)
	}
	if err := m.WriteText("alice", "dua.txt", half, 1); !errors.Is(err, ErrQuota) {
		t.Fatalf("tulis kedua err = %v, mau ErrQuota", err)
	}
	if _, err := m.Upload("alice", ".", "tiga.txt", strings.NewReader(strings.Repeat("x", 500*1024)), 1); !errors.Is(err, ErrQuota) {
		t.Fatalf("upload melebihi kuota err = %v", err)
	}
}

func TestConcurrentUploadRespectsQuota(t *testing.T) {
	m, _ := newTestManager(t)
	payload := strings.Repeat("c", 700*1024)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := []string{"a.bin", "b.bin"}[i]
			_, err := m.Upload("alice", ".", name, strings.NewReader(payload), 1)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	okCount := 0
	quotaCount := 0
	for err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, ErrQuota):
			quotaCount++
		default:
			t.Fatalf("error tak terduga: %v", err)
		}
	}
	if okCount != 1 || quotaCount != 1 {
		t.Fatalf("ok=%d quota=%d, mau 1 dan 1", okCount, quotaCount)
	}
	usage, err := m.Usage("alice")
	if err != nil || usage > 1<<20 {
		t.Fatalf("usage = %d, %v", usage, err)
	}
}

func TestSymlinkAndCrossUserIsolation(t *testing.T) {
	m, root := newTestManager(t)
	outside := filepath.Join(t.TempDir(), "rahasia.txt")
	if err := os.WriteFile(outside, []byte("rahasia"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Mkdir("alice", "d"); err != nil {
		t.Fatal(err)
	}
	aliceHome := filepath.Join(root, "alice")
	if err := os.Symlink(outside, filepath.Join(aliceHome, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadText("alice", "escape.txt"); err == nil {
		t.Fatal("symlink keluar home harus ditolak")
	}
	if _, err := m.OpenRead("alice", "escape.txt"); err == nil {
		t.Fatal("OpenRead symlink keluar home harus ditolak")
	}
	if err := m.Mkdir("alice", "escape.txt/sub"); err == nil {
		t.Fatal("Mkdir lewat symlink keluar home harus ditolak")
	}

	if err := m.WriteText("bob", "secret.txt", "punya bob", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadText("alice", "../bob/secret.txt"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("traversal lintas user err = %v", err)
	}
	bobHome := filepath.Join(root, "bob")
	if err := os.Symlink(filepath.Join(bobHome, "secret.txt"), filepath.Join(aliceHome, "bob-link.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadText("alice", "bob-link.txt"); err == nil {
		t.Fatal("symlink ke home user lain harus ditolak")
	}
	got, err := m.ReadText("bob", "secret.txt")
	if err != nil || got != "punya bob" {
		t.Fatalf("bob baca file sendiri = %q, %v", got, err)
	}
}

func makeZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractZipRejectsZipSlip(t *testing.T) {
	m, root := newTestManager(t)
	bad := makeZip(t, map[string]string{"../evil.txt": "jahat", "ok.txt": "aman"})
	if _, err := m.Upload("alice", ".", "bad.zip", bytes.NewReader(bad), 1); err != nil {
		t.Fatal(err)
	}
	if err := m.ExtractZip("alice", "bad.zip", 1); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("ExtractZip zip-slip err = %v, mau ErrInvalidPath", err)
	}
	if _, err := os.Stat(filepath.Join(root, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("file evil keluar home dibuat: %v", err)
	}
	abs := makeZip(t, map[string]string{"/abs.txt": "jahat"})
	if _, err := m.Upload("alice", ".", "abs.zip", bytes.NewReader(abs), 1); err != nil {
		t.Fatal(err)
	}
	if err := m.ExtractZip("alice", "abs.zip", 1); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("ExtractZip absolute err = %v", err)
	}
}

func TestExtractZipValid(t *testing.T) {
	m, _ := newTestManager(t)
	good := makeZip(t, map[string]string{
		"site/index.html":    "halo",
		"site/assets/app.js": "console.log(1)",
	})
	if _, err := m.Upload("alice", ".", "good.zip", bytes.NewReader(good), 1); err != nil {
		t.Fatal(err)
	}
	if err := m.ExtractZip("alice", "good.zip", 1); err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	got, err := m.ReadText("alice", "site/assets/app.js")
	if err != nil || got != "console.log(1)" {
		t.Fatalf("hasil extract = %q, %v", got, err)
	}
	quotaZip := makeZip(t, map[string]string{"besar.bin": strings.Repeat("z", 1200*1024)})
	if _, err := m.Upload("alice", ".", "quota.zip", bytes.NewReader(quotaZip), 1); err != nil {
		t.Fatal(err)
	}
	// Isi zip sendiri memakan kuota; extract harus menghitung sisa kuota.
	if err := m.ExtractZip("alice", "quota.zip", 1); !errors.Is(err, ErrQuota) {
		t.Fatalf("ExtractZip melebihi kuota err = %v", err)
	}
}

func TestExtractZipToFolderStripsTopDirectory(t *testing.T) {
	m, root := newTestManager(t)
	data := makeZip(t, map[string]string{
		"laravel/artisan":           "#!/usr/bin/env php",
		"laravel/bootstrap/app.php": "<?php",
		"laravel/public/index.php":  "<?php echo 'ok';",
	})
	if _, err := m.Upload("alice", ".", "laravel.zip", bytes.NewReader(data), 1); err != nil {
		t.Fatal(err)
	}
	if err := m.ExtractZipTo("alice", "laravel.zip", "sites/blog", 1, true); err != nil {
		t.Fatalf("ExtractZipTo: %v", err)
	}
	got, err := m.ReadText("alice", "sites/blog/bootstrap/app.php")
	if err != nil || got != "<?php" {
		t.Fatalf("isi hasil extract = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "alice", "sites", "blog", "laravel")); !os.IsNotExist(err) {
		t.Fatalf("folder induk tidak boleh dibuat ulang: %v", err)
	}
}

func TestExtractZipToFolderKeepsMultipleRoots(t *testing.T) {
	m, _ := newTestManager(t)
	data := makeZip(t, map[string]string{
		"a/one.txt": "satu",
		"b/two.txt": "dua",
	})
	if _, err := m.Upload("alice", ".", "multi.zip", bytes.NewReader(data), 1); err != nil {
		t.Fatal(err)
	}
	if err := m.ExtractZipTo("alice", "multi.zip", "dest", 1, true); err != nil {
		t.Fatalf("ExtractZipTo multi-root: %v", err)
	}
	for path, want := range map[string]string{"dest/a/one.txt": "satu", "dest/b/two.txt": "dua"} {
		got, err := m.ReadText("alice", path)
		if err != nil || got != want {
			t.Fatalf("isi %s = %q, %v", path, got, err)
		}
	}
}

func TestExtractZipRejectsTooManyEntries(t *testing.T) {
	m, _ := newTestManager(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < MaxZipEntries+1; i++ {
		w, err := zw.Create(fmt.Sprintf("f%05d.txt", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Upload("alice", ".", "too-many.zip", bytes.NewReader(buf.Bytes()), 5); err != nil {
		t.Fatal(err)
	}
	if err := m.ExtractZipTo("alice", "too-many.zip", "dest", 5, true); !errors.Is(err, ErrTooManyEntries) {
		t.Fatalf("err = %v, mau ErrTooManyEntries", err)
	}
}

func TestConcurrentOpenWriteReservesQuota(t *testing.T) {
	m, _ := newTestManager(t)
	w1, err := m.OpenWrite("alice", "a.bin", OpenFlags{Write: true, Creat: true, Trunc: true}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Upload("alice", ".", "web.txt", strings.NewReader("x"), 1); !errors.Is(err, ErrQuota) {
		t.Fatalf("upload saat SFTP reservasi kuota penuh err = %v", err)
	}
	w2, err := m.OpenWrite("alice", "b.bin", OpenFlags{Write: true, Creat: true, Trunc: true}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.WriteAt([]byte("x"), 0); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("handle SFTP kedua harus dapat kuota 0, err = %v", err)
	}
	if closer, ok := w2.(io.Closer); ok {
		closer.Close()
	}
	if closer, ok := w1.(io.Closer); ok {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Upload("alice", ".", "web.txt", strings.NewReader("x"), 1); err != nil {
		t.Fatalf("setelah handle SFTP ditutup upload harus jalan: %v", err)
	}
}

func TestOpenWriteTruncateAndQuota(t *testing.T) {
	m, _ := newTestManager(t)
	w, err := m.OpenWrite("alice", "data.bin", OpenFlags{Write: true, Creat: true, Trunc: true}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteAt([]byte("hello"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteAt([]byte("world"), 5); err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteAt(make([]byte, 2<<20), 0); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("WriteAt lewat kuota err = %v, mau ENOSPC", err)
	}
	if closer, ok := w.(io.Closer); ok {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := m.ReadText("alice", "data.bin")
	if err != nil || got != "helloworld" {
		t.Fatalf("isi = %q, %v", got, err)
	}
	if err := m.Truncate("alice", "data.bin", 5, 1); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	got, _ = m.ReadText("alice", "data.bin")
	if got != "hello" {
		t.Fatalf("setelah truncate = %q", got)
	}
	if err := m.Truncate("alice", "data.bin", 2<<20, 1); !errors.Is(err, ErrQuota) {
		t.Fatalf("Truncate lewat kuota err = %v", err)
	}
	if _, err := m.OpenWrite("alice", "data.bin", OpenFlags{Write: true, Creat: true, Excl: true}, 1); !os.IsExist(err) {
		t.Fatalf("Excl file ada err = %v", err)
	}
}

func TestNonRegularFilesRejectedWithoutBlocking(t *testing.T) {
	m, root := newTestManager(t)
	if err := m.Mkdir("alice", "sites"); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(root, "alice", "sites", "pipe")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ReadText("alice", "sites/pipe"); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("ReadText FIFO err = %v", err)
	}
	if _, err := m.OpenRead("alice", "sites/pipe"); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("OpenRead FIFO err = %v", err)
	}
	if _, err := m.OpenWrite("alice", "sites/pipe", OpenFlags{Write: true}, 10); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("OpenWrite FIFO err = %v", err)
	}
	if err := m.Truncate("alice", "sites/pipe", 0, 10); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("Truncate FIFO err = %v", err)
	}
	if _, err := m.List("alice", "sites/pipe"); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("List FIFO err = %v", err)
	}
}
