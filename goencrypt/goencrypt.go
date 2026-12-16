package goencrypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

// ivSize is the size of the initialization vector (the AES block size).
const ivSize = aes.BlockSize

// GoEncrypt is an interface that defines the methods for encrypting and decrypting data.
// It is used to encrypt and decrypt data in a secure way.
type GoEncrypt interface {
	Encrypt(data any) (encrypted string, err error)
	Decrypt(data string) (result []byte, err error)
	DecryptFromBytes(data []byte) (result []byte, err error)
}

// cryp is a struct that implements the GoEncrypt interface.
// It is used to encrypt and decrypt data in a secure way.
type cryp struct {
	secret string
}

// New is a function that creates a new GoEncrypt instance.
// It takes a secret string and returns a GoEncrypt instance.
// The secret is used as the AES key, so it must be exactly
// 16, 24 or 32 bytes long (AES-128, AES-192 or AES-256).
// New panics if the secret has any other length.
func New(secret string) GoEncrypt {
	switch len(secret) {
	case 16, 24, 32:
	default:
		panic(fmt.Sprintf("goencrypt: secret must be exactly 16, 24 or 32 bytes long, got %d", len(secret)))
	}

	return &cryp{secret: secret}
}

// toBytes is a function that converts the data to bytes.
// It takes a data any and returns a byte slice and an error.
func (c *cryp) toBytes(data any) ([]byte, error) {
	return json.Marshal(data)
}

// encode is a function that encodes the data to a base64 string.
// It takes a byte slice and returns a string.
func (c *cryp) encode(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// decode is a function that decodes the data from a base64 string.
// It takes a string and returns a byte slice and an error.
func (c *cryp) decode(data string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(data)
}

// getBlock is a function that returns a new AES cipher block.
// It takes a secret string and returns a cipher.Block and an error.
func (c *cryp) getBlock() (cipher.Block, error) {
	return aes.NewCipher([]byte(c.secret))
}

// Encrypt is a function that encrypts the data.
// It takes a data any and returns a string and an error.
func (c *cryp) Encrypt(data any) (string, error) {
	var (
		enc string
		err error
	)

	b, err := c.toBytes(data)
	if err != nil {
		return enc, err
	}

	blk, err := c.getBlock()
	if err != nil {
		return enc, err
	}

	// A fresh random IV for every message, stored in front of the
	// ciphertext so Decrypt can read it back.
	out := make([]byte, ivSize+len(b))
	iv := out[:ivSize]
	if _, err := rand.Read(iv); err != nil {
		return enc, err
	}

	cfb := cipher.NewCFBEncrypter(blk, iv)
	cfb.XORKeyStream(out[ivSize:], b)

	enc = c.encode(out)

	return enc, nil
}

// Decrypt is a function that decrypts the data.
// It takes a string and returns a byte slice and an error.
func (c *cryp) Decrypt(data string) ([]byte, error) {
	blk, err := c.getBlock()
	if err != nil {
		return nil, err
	}

	raw, err := c.decode(data)
	if err != nil {
		return nil, err
	}

	if len(raw) < ivSize {
		return nil, errors.New("goencrypt: ciphertext too short")
	}
	iv, cText := raw[:ivSize], raw[ivSize:]

	cfb := cipher.NewCFBDecrypter(blk, iv)
	plain := make([]byte, len(cText))
	cfb.XORKeyStream(plain, cText)

	return plain, nil
}

// DecryptFromBytes is a function that decrypts the data from a byte slice.
// It takes a byte slice and returns a byte slice and an error.
func (c *cryp) DecryptFromBytes(data []byte) ([]byte, error) {
	dec, err := c.Decrypt(string(data))
	if err != nil {
		return nil, err
	}

	return dec, nil
}
