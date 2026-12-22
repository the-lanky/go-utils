package gorabbit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/the-lanky/go-utils/v3/goencrypt"
	"go.uber.org/zap"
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

// legacyMessage was published by gorabbit before it used goencrypt, from
// map[string]string{"id": "42"} with the secret "0123456789abcdef".
const legacyMessage = "5lolxf5lytOC+/kc1eFKgozAvQGHCUFDXK47"

func TestDecryptReadsLegacyMessages(t *testing.T) {
	for _, c := range []*crypto{initCrypto("0123456789abcdef"), initCrypto("0123456789abcdef", goencrypt.WithAEAD())} {
		plain, err := c.decrypt(legacyMessage)
		if err != nil || string(plain) != `{"id":"42"}` {
			t.Fatalf("decrypt(legacy) = %q, %v", plain, err)
		}
	}
}

func TestDefaultPublishFormatUnchanged(t *testing.T) {
	enc, err := initCrypto("0123456789abcdef").encrypt("x")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(string(enc), "v2:") {
		t.Fatalf("default body %q uses the AES-GCM format", enc)
	}
}

func TestAEADMessagesReadByDefaultConsumer(t *testing.T) {
	secret := "0123456789abcdef"
	enc, err := initCrypto(secret, goencrypt.WithAEAD()).encrypt(map[string]string{"id": "42"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(enc), "v2:") {
		t.Fatalf("body %q lacks the v2: marker", enc)
	}
	plain, err := initCrypto(secret).decrypt(string(enc))
	if err != nil || string(plain) != `{"id":"42"}` {
		t.Fatalf("decrypt = %q, %v", plain, err)
	}

	tampered := string(enc[:len(enc)-4]) + "AAAA"
	if _, err := initCrypto(secret).decrypt(tampered); !errors.Is(err, goencrypt.ErrAuthFailed) {
		t.Fatalf("tampered: err = %v, want goencrypt.ErrAuthFailed", err)
	}
}

func TestSettingsCryptoOptions(t *testing.T) {
	if n := len(settings{}.cryptoOptions()); n != 0 {
		t.Fatalf("without WithAEAD: %d options", n)
	}
	var s settings
	WithAEAD()(&s)
	enc, err := initCrypto("0123456789abcdef", s.cryptoOptions()...).encrypt("x")
	if err != nil || !strings.HasPrefix(string(enc), "v2:") {
		t.Fatalf("with WithAEAD: %q, %v", enc, err)
	}
}

func TestOpenRejectsAEADWithoutSecret(t *testing.T) {
	_, err := Open(context.Background(), GoRabbitConfiguration{Host: "127.0.0.1", Port: "1"}, zap.NewNop(), WithAEAD())
	if err == nil || err.Error() != "gorabbit: WithAEAD needs a secret" {
		t.Fatalf("err = %v, want the WithAEAD secret error", err)
	}
}
