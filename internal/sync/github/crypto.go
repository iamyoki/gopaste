package github

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	envelopeVersion = 1
	envelopeAlg     = "AES-256-GCM"
	envelopeKDF     = "PBKDF2-SHA256"
	defaultKDFIters = 100000
	maxKDFIters     = 1000000
	aesKeyLen       = 32
	saltLen         = 16
	gcmNonceLen     = 12
)

var (
	// ErrPassphraseRequired indicates encryption or decryption was attempted
	// without a non-empty passphrase.
	ErrPassphraseRequired = errors.New("github sync: encryption passphrase is required")
	// ErrDecryptionFailed indicates the payload could not be decrypted with the
	// provided passphrase or is corrupted.
	ErrDecryptionFailed = errors.New("github sync: decryption failed")
)

type encryptedEnvelope struct {
	Version    int    `json:"v"`
	Encrypted  bool   `json:"enc"`
	Alg        string `json:"alg"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iter"`
	Salt       string `json:"salt"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// Encrypt encrypts plaintext with AES-256-GCM using a key derived from
// passphrase via PBKDF2-SHA256 with a random salt and nonce.
func Encrypt(plaintext []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrPassphraseRequired
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("github sync: generate salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, defaultKDFIters, aesKeyLen)
	if err != nil {
		return nil, fmt.Errorf("github sync: derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("github sync: init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("github sync: init gcm: %w", err)
	}
	nonce := make([]byte, gcmNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("github sync: generate nonce: %w", err)
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, nil)
	env := encryptedEnvelope{
		Version:    envelopeVersion,
		Encrypted:  true,
		Alg:        envelopeAlg,
		KDF:        envelopeKDF,
		Iterations: defaultKDFIters,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ciphertext),
	}
	return json.Marshal(env)
}

// IsEncryptedEnvelope reports whether data looks like a GoPaste encrypted envelope.
func IsEncryptedEnvelope(data []byte) bool {
	var env encryptedEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return false
	}
	return env.Version == envelopeVersion && env.Encrypted && env.Alg == envelopeAlg
}

// Decrypt opens an encryptedEnvelope produced by Encrypt using passphrase.
func Decrypt(data []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrPassphraseRequired
	}
	var env encryptedEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("%w: invalid envelope", ErrDecryptionFailed)
	}
	if env.Version != envelopeVersion || !env.Encrypted || env.Alg != envelopeAlg || env.KDF != envelopeKDF || env.Iterations <= 0 || env.Iterations > maxKDFIters {
		return nil, fmt.Errorf("%w: unsupported envelope format", ErrDecryptionFailed)
	}
	salt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil || len(salt) == 0 {
		return nil, fmt.Errorf("%w: invalid salt", ErrDecryptionFailed)
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil || len(nonce) != gcmNonceLen {
		return nil, fmt.Errorf("%w: invalid nonce", ErrDecryptionFailed)
	}
	ciphertext, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid ciphertext", ErrDecryptionFailed)
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, env.Iterations, aesKeyLen)
	if err != nil {
		return nil, fmt.Errorf("github sync: derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("github sync: init cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("github sync: init gcm: %w", err)
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, ErrDecryptionFailed
	}
	return plaintext, nil
}
