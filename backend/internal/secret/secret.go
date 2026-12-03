// Package secret encrypts API keys and client secrets (AES-256-GCM) for storage in the DB.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

type Box struct{ aead cipher.AEAD }

// New accepts a base64-encoded 32-byte key; other values are derived via SHA-256
// (convenient for development; set a real random key in production).
func New(key string) (*Box, error) {
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		sum := sha256.Sum256([]byte(key))
		raw = sum[:]
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func (b *Box) Encrypt(plain string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b.aead.Seal(nonce, nonce, []byte(plain), nil)), nil
}

func (b *Box) Decrypt(enc string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	if len(raw) < b.aead.NonceSize() {
		return "", errors.New("ciphertext zu kurz")
	}
	plain, err := b.aead.Open(nil, raw[:b.aead.NonceSize()], raw[b.aead.NonceSize():], nil)
	return string(plain), err
}

// Seal encrypts plain into nonce||ciphertext (raw bytes, e.g. for a bytea column). ad (additional data, may be nil)
// binds the ciphertext to its context: Open fails unless it gets the same ad.
func (b *Box) Seal(plain, ad []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, plain, ad), nil
}

// Open decrypts the output of Seal (with the same additional data).
func (b *Box) Open(enc, ad []byte) ([]byte, error) {
	if len(enc) < b.aead.NonceSize() {
		return nil, errors.New("ciphertext too short")
	}
	return b.aead.Open(nil, enc[:b.aead.NonceSize()], enc[b.aead.NonceSize():], ad)
}
