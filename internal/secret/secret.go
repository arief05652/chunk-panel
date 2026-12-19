package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const keySize = 32

// LoadOrCreateKey membaca key 32 byte dari path, atau membuat file baru mode 0600.
func LoadOrCreateKey(path string) ([]byte, error) {
	key, err := LoadKey(path)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("buat direktori key: %w", err)
	}
	raw := make([]byte, keySize)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("buat key acak: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw) + "\n"
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return LoadKey(path)
		}
		return nil, fmt.Errorf("buat file key: %w", err)
	}
	if _, err := f.WriteString(encoded); err != nil {
		f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("tulis file key: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("tutup file key: %w", err)
	}
	return raw, nil
}

// LoadKey membaca key 32 byte (base64 atau raw) dari path.
func LoadKey(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(data))
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(decoded) == keySize {
		return decoded, nil
	}
	if decoded, err := base64.RawStdEncoding.DecodeString(trimmed); err == nil && len(decoded) == keySize {
		return decoded, nil
	}
	raw := []byte(trimmed)
	if len(raw) == keySize {
		return raw, nil
	}
	return nil, errors.New("key harus 32 byte (base64 atau raw)")
}

// LoadOrCreateSecret membaca secret string dari path, atau membuat file baru mode 0600.
func LoadOrCreateSecret(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		secret := strings.TrimSpace(string(data))
		if secret == "" {
			return "", errors.New("secret kosong")
		}
		return secret, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("buat direktori secret: %w", err)
	}
	raw := make([]byte, keySize)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("buat secret acak: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw) + "\n"
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return LoadOrCreateSecret(path)
		}
		return "", fmt.Errorf("buat file secret: %w", err)
	}
	if _, err := f.WriteString(encoded); err != nil {
		f.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("tulis file secret: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("tutup file secret: %w", err)
	}
	return strings.TrimSpace(encoded), nil
}

// Encrypt mengenkripsi plaintext dengan AES-256-GCM.
func Encrypt(key []byte, plaintext string) (string, error) {
	if len(key) != keySize {
		return "", errors.New("key harus 32 byte")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

// Decrypt mendekripsi hasil Encrypt.
func Decrypt(key []byte, encoded string) (string, error) {
	if len(key) != keySize {
		return "", errors.New("key harus 32 byte")
	}
	data, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("ciphertext terlalu pendek")
	}
	nonce, ciphertext := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("dekripsi: %w", err)
	}
	return string(plain), nil
}
