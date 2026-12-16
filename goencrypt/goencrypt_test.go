package goencrypt

import (
	"encoding/json"
	"strings"
	"testing"
)

type payload struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func TestRoundTripAllKeySizes(t *testing.T) {
	for _, n := range []int{16, 24, 32} {
		secret := strings.Repeat("k", n)
		in := payload{Name: "hello", Count: n}

		enc, err := New(secret).Encrypt(in)
		if err != nil {
			t.Fatalf("key %d: encrypt: %v", n, err)
		}

		// A different instance with the same secret must decrypt it,
		// as happens after a restart or on another server.
		plain, err := New(secret).Decrypt(enc)
		if err != nil {
			t.Fatalf("key %d: decrypt: %v", n, err)
		}
		var out payload
		if err := json.Unmarshal(plain, &out); err != nil {
			t.Fatalf("key %d: unmarshal %q: %v", n, plain, err)
		}
		if out != in {
			t.Fatalf("key %d: got %+v, want %+v", n, out, in)
		}

		fromBytes, err := New(secret).DecryptFromBytes([]byte(enc))
		if err != nil || string(fromBytes) != string(plain) {
			t.Fatalf("key %d: DecryptFromBytes = %q, %v", n, fromBytes, err)
		}
	}
}

func TestEncryptUsesFreshIV(t *testing.T) {
	c := New(strings.Repeat("k", 32))
	a, _ := c.Encrypt("same")
	b, _ := c.Encrypt("same")
	if a == b {
		t.Fatal("encrypting the same value twice gave the same ciphertext")
	}
}

func TestDecryptRejectsShortInput(t *testing.T) {
	if _, err := New(strings.Repeat("k", 16)).Decrypt("YWJj"); err == nil {
		t.Fatal("expected an error for input shorter than the IV")
	}
}

func TestNewRejectsBadKeyLength(t *testing.T) {
	for _, n := range []int{0, 15, 25, 33} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("key length %d: expected panic", n)
				}
			}()
			New(strings.Repeat("k", n))
		}()
	}
}
