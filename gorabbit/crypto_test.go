package gorabbit

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCryptoRoundTripAllKeySizes(t *testing.T) {
	for _, n := range []int{16, 24, 32} {
		secret := strings.Repeat("s", n)
		if err := validateKey(secret); err != nil {
			t.Fatalf("key %d: validateKey: %v", n, err)
		}

		in := map[string]any{"topic": "user.created", "id": float64(n)}
		enc, err := initCrypto(secret).encrypt(in)
		if err != nil {
			t.Fatalf("key %d: encrypt: %v", n, err)
		}

		plain, err := initCrypto(secret).decrypt(string(enc))
		if err != nil {
			t.Fatalf("key %d: decrypt: %v", n, err)
		}
		var out map[string]any
		if err := json.Unmarshal(plain, &out); err != nil {
			t.Fatalf("key %d: unmarshal %q: %v", n, plain, err)
		}
		if out["topic"] != in["topic"] || out["id"] != in["id"] {
			t.Fatalf("key %d: got %v, want %v", n, out, in)
		}
	}
}

func TestValidateKeyRejectsBadLengths(t *testing.T) {
	for _, n := range []int{1, 15, 23, 25, 31, 33, 64} {
		if err := validateKey(strings.Repeat("s", n)); err == nil {
			t.Errorf("key length %d: expected an error", n)
		}
	}
}

func TestInitCryptoAllowsEmptySecret(t *testing.T) {
	// Encryption disabled: initCrypto must not panic and toBytes must work.
	c := initCrypto("")
	b, err := c.toBytes(map[string]int{"a": 1})
	if err != nil || string(b) != `{"a":1}` {
		t.Fatalf("toBytes = %q, %v", b, err)
	}
}
