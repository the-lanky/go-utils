package goauth

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"fmt"

	"github.com/golang-jwt/jwt/v5"
)

// SignConfig contains an explicit signing algorithm and key. Use a []byte
// secret for HMAC or the matching parsed private key for asymmetric signing.
type SignConfig struct {
	Algorithm string `mapstructure:"algorithm"`
	Key       any    `mapstructure:"-"`
}

// Sign signs the supplied claims with the configured key. Set exp, and any
// issuer or audience required by the verifier, in claims.
func Sign(claims jwt.Claims, cfg SignConfig) (string, error) {
	if nilClaims(claims) {
		return "", fmt.Errorf("goauth: claims are required")
	}
	method := jwt.GetSigningMethod(cfg.Algorithm)
	if !validVerificationKey(method, verificationKey(cfg.Key)) {
		return "", fmt.Errorf("goauth: invalid signing key or unsupported algorithm %q", cfg.Algorithm)
	}
	return jwt.NewWithClaims(method, claims).SignedString(cfg.Key)
}

func verificationKey(key any) any {
	switch key := key.(type) {
	case *rsa.PrivateKey:
		if key != nil {
			return &key.PublicKey
		}
	case *ecdsa.PrivateKey:
		if key != nil {
			return &key.PublicKey
		}
	case ed25519.PrivateKey:
		if len(key) == ed25519.PrivateKeySize {
			return key.Public()
		}
	case []byte:
		return key
	}
	return nil
}
