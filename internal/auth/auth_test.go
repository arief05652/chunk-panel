package auth

import (
	"strings"
	"testing"
)

func TestHashAndCheckPassword(t *testing.T) {
	hash, err := HashPassword("password123")
	if err != nil {
		t.Fatalf("HashPassword gagal: %v", err)
	}
	if !CheckPassword(hash, "password123") {
		t.Fatal("password benar ditolak")
	}
	if CheckPassword(hash, "salah123") {
		t.Fatal("password salah diterima")
	}
}

func TestPasswordValidation(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("password pendek harus ditolak")
	}
	if _, err := HashPassword(strings.Repeat("a", MaxPasswordLen+1)); err == nil {
		t.Fatal("password terlalu panjang harus ditolak")
	}
}

func TestNewTokenAndHash(t *testing.T) {
	a, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if a == "" || a == b {
		t.Fatal("token harus acak dan unik")
	}
	if HashToken(a) != HashToken(a) || len(HashToken(a)) != 64 {
		t.Fatal("HashToken tidak deterministik atau panjang salah")
	}
	if HashToken(a) == a {
		t.Fatal("token tersimpan harus dalam bentuk hash")
	}
	if !Equal(a, a) || Equal(a, b) {
		t.Fatal("Equal salah")
	}
}
