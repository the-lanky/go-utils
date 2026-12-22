package goencrypt

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const testKey = "0123456789abcdef"

// legacyCFB was made by goencrypt before WithAEAD existed, from
// map[string]any{"id": 1} with testKey.
const legacyCFB = "Jl62CqPPtZKTtKyUiB24qGnXVkvEDGar"

func TestDecryptReadsLegacyCFB(t *testing.T) {
	for _, c := range []GoEncrypt{New(testKey), New(testKey, WithAEAD())} {
		plain, err := c.Decrypt(legacyCFB)
		if err != nil || string(plain) != `{"id":1}` {
			t.Fatalf("Decrypt(legacy) = %q, %v", plain, err)
		}
	}
}

func TestDefaultEncryptIsUnmarked(t *testing.T) {
	enc, err := New(testKey).Encrypt("x")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(enc, aeadPrefix) {
		t.Fatalf("default output %q has the AEAD prefix", enc)
	}
}

func TestAEADRoundTripAllKeySizes(t *testing.T) {
	for _, n := range []int{16, 24, 32} {
		secret := strings.Repeat("k", n)
		enc, err := New(secret, WithAEAD()).Encrypt(map[string]int{"n": n})
		if err != nil {
			t.Fatalf("key %d: encrypt: %v", n, err)
		}
		if !strings.HasPrefix(enc, aeadPrefix) {
			t.Fatalf("key %d: output %q lacks %q", n, enc, aeadPrefix)
		}
		// A reader without WithAEAD must still read it.
		plain, err := New(secret).Decrypt(enc)
		if err != nil {
			t.Fatalf("key %d: decrypt: %v", n, err)
		}
		if want := `{"n":` + strconv.Itoa(n) + `}`; string(plain) != want {
			t.Fatalf("key %d: got %q, want %q", n, plain, want)
		}
	}
}

func TestAEADUsesFreshNonce(t *testing.T) {
	c := New(testKey, WithAEAD())
	a, _ := c.Encrypt("same")
	b, _ := c.Encrypt("same")
	if a == b {
		t.Fatal("encrypting the same value twice gave the same ciphertext")
	}
}

func TestAEADDetectsTampering(t *testing.T) {
	c := New(testKey, WithAEAD())
	enc, err := c.Encrypt(map[string]any{"amount": 100})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, aeadPrefix))
	for i := range raw {
		mod := append([]byte(nil), raw...)
		mod[i] ^= 1
		_, err := c.Decrypt(aeadPrefix + base64.StdEncoding.EncodeToString(mod))
		if !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("byte %d flipped: err = %v, want ErrAuthFailed", i, err)
		}
	}
}

func TestAEADRejectsWrongKey(t *testing.T) {
	enc, _ := New(testKey, WithAEAD()).Encrypt("secret")
	_, err := New("fedcba9876543210").Decrypt(enc)
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("err = %v, want ErrAuthFailed", err)
	}
}

func TestDecryptInvalidCiphertext(t *testing.T) {
	c := New(testKey)
	for _, in := range []string{
		"YWJj",              // CFB, shorter than the IV
		"not base64!",       // CFB, bad base64
		aeadPrefix,          // GCM, empty
		aeadPrefix + "YWJj", // GCM, shorter than nonce + tag
		aeadPrefix + "%%%%", // GCM, bad base64
	} {
		_, err := c.Decrypt(in)
		if !errors.Is(err, ErrInvalidCiphertext) {
			t.Errorf("Decrypt(%q) err = %v, want ErrInvalidCiphertext", in, err)
		}
	}
}

func TestBadBase64KeepsCause(t *testing.T) {
	_, err := New(testKey).Decrypt("not base64!")
	var cause base64.CorruptInputError
	if !errors.As(err, &cause) {
		t.Fatalf("err = %v, want it to wrap base64.CorruptInputError", err)
	}
}

func TestConcurrentUse(t *testing.T) {
	c := New(testKey, WithAEAD())
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				enc, err := c.Encrypt("x")
				if err != nil {
					t.Error(err)
					return
				}
				if p, err := c.Decrypt(enc); err != nil || string(p) != `"x"` {
					t.Errorf("Decrypt = %q, %v", p, err)
					return
				}
			}
		})
	}
	wg.Wait()
}
