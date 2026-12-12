package db

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kevindiu/kurokoAI/internal/config"
)

const encPrefix = "enc:v1:"

func (s *Store) encryptionKey() []byte {
	seed := os.Getenv("KUROKO_MASTER_KEY")
	if seed == "" {
		seed = "kuroko-at-rest:" + s.adminDSN
	}
	sum := sha256.Sum256([]byte(seed))
	return sum[:]
}

func encryptSecret(key []byte, plaintext string) (string, error) {
	if plaintext == "" || plaintext == "ollama" || strings.HasPrefix(plaintext, encPrefix) {
		return plaintext, nil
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
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(ciphertext), nil
}

func decryptSecret(key []byte, stored string) (string, error) {
	if !strings.HasPrefix(stored, encPrefix) {
		return stored, nil // backward compatible with unencrypted keys
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, encPrefix))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("ciphertext too short")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

func (s *Store) encryptSettings(in config.RuntimeSettings) (config.RuntimeSettings, error) {
	out := in
	out.Providers = make([]config.ProviderConfig, len(in.Providers))
	key := s.encryptionKey()
	for i, p := range in.Providers {
		enc, err := encryptSecret(key, p.APIKey)
		if err != nil {
			return out, err
		}
		p.APIKey = enc
		out.Providers[i] = p
	}
	return out, nil
}

func (s *Store) decryptSettings(in config.RuntimeSettings) config.RuntimeSettings {
	out := in
	out.Providers = make([]config.ProviderConfig, len(in.Providers))
	key := s.encryptionKey()
	for i, p := range in.Providers {
		if dec, err := decryptSecret(key, p.APIKey); err == nil {
			p.APIKey = dec
		}
		out.Providers[i] = p
	}
	return out
}
