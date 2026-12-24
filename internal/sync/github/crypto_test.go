package github

import (
	"bytes"
	"errors"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	plaintext := []byte(`{"version":1,"clips":[{"text":"hello 世界"}]}`)
	passphrase := "correct-horse-battery-staple"

	enc, err := Encrypt(plaintext, passphrase)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if bytes.Contains(enc, []byte("hello")) {
		t.Fatal("expected encrypted envelope to hide plaintext")
	}
	if !IsEncryptedEnvelope(enc) {
		t.Fatal("expected IsEncryptedEnvelope to return true")
	}

	got, err := Decrypt(enc, passphrase)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("Decrypt got %q, want %q", got, plaintext)
	}

	// Wrong passphrase fails with ErrDecryptionFailed.
	if _, err := Decrypt(enc, "wrong-passphrase"); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("Decrypt wrong passphrase err = %v, want ErrDecryptionFailed", err)
	}

	// Empty passphrase fails clearly.
	if _, err := Encrypt(plaintext, ""); !errors.Is(err, ErrPassphraseRequired) {
		t.Fatalf("Encrypt empty passphrase err = %v, want ErrPassphraseRequired", err)
	}
	if _, err := Decrypt(enc, ""); !errors.Is(err, ErrPassphraseRequired) {
		t.Fatalf("Decrypt empty passphrase err = %v, want ErrPassphraseRequired", err)
	}

	// Two encryptions of the same plaintext produce distinct ciphertext (random salt & nonce).
	enc2, err := Encrypt(plaintext, passphrase)
	if err != nil {
		t.Fatalf("second Encrypt: %v", err)
	}
	if bytes.Equal(enc, enc2) {
		t.Fatal("expected distinct salt/nonce for repeated encryptions")
	}
}

func TestDecryptRejectsExcessiveIterations(t *testing.T) {
	tampered := []byte(`{"v":1,"enc":true,"alg":"AES-256-GCM","kdf":"PBKDF2-SHA256","iter":1000001,"salt":"AQID","nonce":"AQIDBAUGBwgJCgsM","ciphertext":"AQID"}`)
	if _, err := Decrypt(tampered, "passphrase"); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("Decrypt with excessive iter err = %v, want ErrDecryptionFailed", err)
	}
}
