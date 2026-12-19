package secret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOrCreateKeyAndRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "db.key")
	key, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatalf("LoadOrCreateKey: %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("panjang key = %d", len(key))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode key = %o, mau 600", info.Mode().Perm())
	}
	key2, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(key) != string(key2) {
		t.Fatal("key berubah saat dimuat ulang")
	}

	enc, err := Encrypt(key, "rahasia-database")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if strings.Contains(enc, "rahasia") {
		t.Fatal("ciphertext tidak boleh memuat plaintext")
	}
	plain, err := Decrypt(key, enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if plain != "rahasia-database" {
		t.Fatalf("plaintext = %q", plain)
	}
	other := make([]byte, 32)
	if _, err := Decrypt(other, enc); err == nil {
		t.Fatal("key salah harus gagal dekripsi")
	}
}

func TestLoadOrCreateSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sso.key")
	first, err := LoadOrCreateSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreateSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	if first == "" || first != second {
		t.Fatalf("secret tidak konsisten: %q %q", first, second)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode secret = %o", info.Mode().Perm())
	}
}
