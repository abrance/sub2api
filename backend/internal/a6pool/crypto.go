package a6pool

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

// ErrMissingEncKey 表示未配置凭据加密密钥。
var ErrMissingEncKey = errors.New("a6pool: A6POOL_ENC_KEY is not configured (expected 32-byte hex)")

// Cipher 负责凭据的 AES-256-GCM 加解密。
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher 用 32 字节（64 个 hex 字符）密钥构造 Cipher。
func NewCipher(hexKey string) (*Cipher, error) {
	key, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, fmt.Errorf("a6pool: decode A6POOL_ENC_KEY: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("a6pool: A6POOL_ENC_KEY must be 32 bytes (64 hex chars), got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt 返回 nonce||ciphertext。
func (c *Cipher) Encrypt(plain string) ([]byte, error) {
	if c == nil || c.aead == nil {
		return nil, ErrMissingEncKey
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return c.aead.Seal(nonce, nonce, []byte(plain), nil), nil
}

// Decrypt 解开 nonce||ciphertext。
func (c *Cipher) Decrypt(sealed []byte) (string, error) {
	if c == nil || c.aead == nil {
		return "", ErrMissingEncKey
	}
	n := c.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("a6pool: ciphertext too short")
	}
	out, err := c.aead.Open(nil, sealed[:n], sealed[n:], nil)
	if err != nil {
		return "", fmt.Errorf("a6pool: decrypt: %w", err)
	}
	return string(out), nil
}

// Redact 把密钥打码成前 4 + 后 4（不足时全打码），用于接口返回与日志。
func Redact(secret string) string {
	if secret == "" {
		return ""
	}
	r := []rune(secret)
	if len(r) <= 8 {
		return "****"
	}
	return string(r[:4]) + "****" + string(r[len(r)-4:])
}
