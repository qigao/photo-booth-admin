package secretbox

import (
	"encoding/base64"
	"testing"
)

func TestEncryptDecryptString(t *testing.T) {
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))

	encrypted, err := EncryptString("secret-value")
	if err != nil {
		t.Fatalf("EncryptString returned error: %v", err)
	}
	if encrypted == "secret-value" {
		t.Fatal("encrypted value must not equal plaintext")
	}
	if !IsEncrypted(encrypted) {
		t.Fatal("encrypted value must carry the encryption prefix")
	}

	decrypted, err := DecryptString(encrypted)
	if err != nil {
		t.Fatalf("DecryptString returned error: %v", err)
	}
	if decrypted != "secret-value" {
		t.Fatalf("decrypted value = %q, want %q", decrypted, "secret-value")
	}
}

func TestDecryptStringRejectsPlaintext(t *testing.T) {
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))

	if _, err := DecryptString("secret-value"); err == nil {
		t.Fatal("DecryptString must reject plaintext")
	}
}

func TestEncryptStringRequiresKey(t *testing.T) {
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", "")

	if _, err := EncryptString("secret-value"); err == nil {
		t.Fatal("EncryptString must require PAYMENT_CONFIG_ENCRYPTION_KEY")
	}
}

func TestEncryptStringRejectsShortKey(t *testing.T) {
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("short-key")))

	if _, err := EncryptString("secret-value"); err == nil {
		t.Fatal("EncryptString must reject keys that are not 32 bytes")
	}
}
