package goencrypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ivSize is the size of the initialization vector (the AES block size).
const ivSize = aes.BlockSize

// aeadPrefix marks AES-GCM ciphertext. A colon never occurs in standard
// base64, so it can't be confused with the unmarked AES-CFB format.
const aeadPrefix = "v2:"

var (
	// ErrInvalidCiphertext means the input is not valid base64 or is too
	// short to hold a message.
	ErrInvalidCiphertext = errors.New("goencrypt: invalid ciphertext")
	// ErrAuthFailed means an AES-GCM message was modified, or was encrypted
	// with a different secret.
	ErrAuthFailed = errors.New("goencrypt: message authentication failed")
)

// GoEncrypt is an interface that defines the methods for encrypting and decrypting data.
// It is used to encrypt and decrypt data in a secure way.
type GoEncrypt interface {
	Encrypt(data any) (encrypted string, err error)
	Decrypt(data string) (result []byte, err error)
	DecryptFromBytes(data []byte) (result []byte, err error)
}

// Option customizes New.
type Option func(*cryp)

// WithAEAD makes Encrypt use AES-GCM, which detects modified ciphertext.
// The output starts with "v2:". Decrypt reads both formats whether or not
// this option is set, so upgrade every reader before turning it on for the
// writers. AES-GCM becomes the default in the next major version.
func WithAEAD() Option {
	return func(c *cryp) { c.aead = true }
}

// cryp is a struct that implements the GoEncrypt interface.
// It is used to encrypt and decrypt data in a secure way.
type cryp struct {
	block cipher.Block
	gcm   cipher.AEAD
	aead  bool
}

// New is a function that creates a new GoEncrypt instance.
// It takes a secret string and returns a GoEncrypt instance.
// The secret is used as the AES key, so it must be exactly
// 16, 24 or 32 bytes long (AES-128, AES-192 or AES-256).
// New panics if the secret has any other length.
//
// By default Encrypt uses AES-CFB, which does not detect modified
// ciphertext; pass WithAEAD to use AES-GCM instead.
func New(secret string, opts ...Option) GoEncrypt {
	switch len(secret) {
	case 16, 24, 32:
	default:
		panic(fmt.Sprintf("goencrypt: secret must be exactly 16, 24 or 32 bytes long, got %d", len(secret)))
	}

	// Neither call can fail for a valid key length.
	block, err := aes.NewCipher([]byte(secret))
	if err != nil {
		panic(fmt.Sprintf("goencrypt: %v", err))
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		panic(fmt.Sprintf("goencrypt: %v", err))
	}

	c := &cryp{block: block, gcm: gcm}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Encrypt encodes data as JSON and encrypts it. The result is base64 text,
// prefixed with "v2:" when WithAEAD is set.
func (c *cryp) Encrypt(data any) (string, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	if c.aead {
		return c.encryptGCM(b)
	}
	return c.encryptCFB(b)
}

// encryptGCM returns "v2:" + base64(nonce | ciphertext | tag).
func (c *cryp) encryptGCM(plain []byte) (string, error) {
	nonce := make([]byte, c.gcm.NonceSize(), c.gcm.NonceSize()+len(plain)+c.gcm.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := c.gcm.Seal(nonce, nonce, plain, nil)
	return aeadPrefix + base64.StdEncoding.EncodeToString(out), nil
}

// encryptCFB returns base64(iv | ciphertext), the format before WithAEAD.
func (c *cryp) encryptCFB(plain []byte) (string, error) {
	// A fresh random IV for every message, stored in front of the
	// ciphertext so Decrypt can read it back.
	out := make([]byte, ivSize+len(plain))
	iv := out[:ivSize]
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	cipher.NewCFBEncrypter(c.block, iv).XORKeyStream(out[ivSize:], plain)
	return base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt returns the JSON bytes of a message from Encrypt, in either
// format. Bad input gives an error matching ErrInvalidCiphertext, and a
// modified or foreign AES-GCM message one matching ErrAuthFailed. An AES-CFB
// message can't be checked, so modifying one gives garbage, not an error.
func (c *cryp) Decrypt(data string) ([]byte, error) {
	if rest, ok := strings.CutPrefix(data, aeadPrefix); ok {
		return c.decryptGCM(rest)
	}
	return c.decryptCFB(data)
}

func (c *cryp) decryptGCM(data string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCiphertext, err)
	}
	ns := c.gcm.NonceSize()
	if len(raw) < ns+c.gcm.Overhead() {
		return nil, fmt.Errorf("%w: too short", ErrInvalidCiphertext)
	}
	plain, err := c.gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return nil, ErrAuthFailed
	}
	return plain, nil
}

func (c *cryp) decryptCFB(data string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCiphertext, err)
	}
	if len(raw) < ivSize {
		return nil, fmt.Errorf("%w: too short", ErrInvalidCiphertext)
	}
	iv, cText := raw[:ivSize], raw[ivSize:]
	plain := make([]byte, len(cText))
	cipher.NewCFBDecrypter(c.block, iv).XORKeyStream(plain, cText)
	return plain, nil
}

// DecryptFromBytes is a function that decrypts the data from a byte slice.
// It takes a byte slice and returns a byte slice and an error.
func (c *cryp) DecryptFromBytes(data []byte) ([]byte, error) {
	return c.Decrypt(string(data))
}
