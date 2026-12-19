// Package goauth provides JWT authentication and role checks for Fiber.
package goauth

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

// Config sets the verification key, accepted claims and token source.
// Supply a Secret for HMAC or a parsed PublicKey for asymmetric verification.
type Config struct {
	Secret                 []byte            `mapstructure:"secret"`
	PublicKey              any               `mapstructure:"-"`
	Algorithms             []string          `mapstructure:"algorithms"`
	Issuer                 string            `mapstructure:"issuer"`
	Audience               string            `mapstructure:"audience"`
	Leeway                 time.Duration     `mapstructure:"leeway"`
	TokenLookup            string            `mapstructure:"tokenLookup"`
	AllowMissingExpiration bool              `mapstructure:"allowMissingExpiration"`
	Claims                 func() jwt.Claims `mapstructure:"-"`
}

// JWT returns authentication middleware or a configuration error. The default
// lookup is "header:Authorization" with the Bearer scheme. Other headers,
// cookies and query parameters hold the raw token ("header:X-Token",
// "cookie:session", "query:token"). Configure one source per middleware.
// HMAC defaults to HS256. Public keys require an explicit algorithm allowlist.
// The Claims factory must return a fresh value for each request.
func JWT(cfg Config) (fiber.Handler, error) {
	if (len(cfg.Secret) == 0) == (cfg.PublicKey == nil) {
		return nil, fmt.Errorf("goauth: set exactly one of Secret or PublicKey")
	}
	if cfg.Leeway < 0 {
		return nil, fmt.Errorf("goauth: Leeway must be nonnegative")
	}
	lookup, err := tokenLookup(cfg.TokenLookup)
	if err != nil {
		return nil, err
	}

	algorithms := slices.Clone(cfg.Algorithms)
	key := cfg.PublicKey
	if len(cfg.Secret) > 0 {
		key = slices.Clone(cfg.Secret)
		if len(algorithms) == 0 {
			algorithms = []string{jwt.SigningMethodHS256.Alg()}
		}
	}
	if len(algorithms) == 0 {
		return nil, fmt.Errorf("goauth: Algorithms is required with PublicKey")
	}
	for _, algorithm := range algorithms {
		if !validVerificationKey(jwt.GetSigningMethod(algorithm), key) {
			return nil, fmt.Errorf("goauth: invalid verification key or unsupported algorithm %q", algorithm)
		}
	}

	options := []jwt.ParserOption{
		jwt.WithValidMethods(algorithms),
		jwt.WithStrictDecoding(),
		jwt.WithLeeway(cfg.Leeway),
	}
	if !cfg.AllowMissingExpiration {
		options = append(options, jwt.WithExpirationRequired())
	}
	if cfg.Issuer != "" {
		options = append(options, jwt.WithIssuer(cfg.Issuer))
	}
	if cfg.Audience != "" {
		options = append(options, jwt.WithAudience(cfg.Audience))
	}
	parser := jwt.NewParser(options...)
	factory := cfg.Claims
	if factory == nil {
		factory = func() jwt.Claims { return jwt.MapClaims{} }
	}
	keyFunc := func(*jwt.Token) (any, error) { return key, nil }

	return func(c fiber.Ctx) error {
		raw := lookup(c)
		if raw == "" {
			return fiber.ErrUnauthorized
		}
		claims := factory()
		if nilClaims(claims) {
			return fiber.ErrInternalServerError
		}
		token, err := parser.ParseWithClaims(raw, claims, keyFunc)
		if err != nil || !token.Valid {
			return fiber.ErrUnauthorized
		}

		ctx := withClaims(c.Context(), token.Claims)
		if subject, err := token.Claims.GetSubject(); err == nil && subject != "" {
			ctx = gologger.WithFields(ctx, zap.String("userId", subject))
		}
		c.SetContext(ctx)
		return c.Next()
	}, nil
}

func validVerificationKey(method jwt.SigningMethod, key any) bool {
	switch method := method.(type) {
	case *jwt.SigningMethodHMAC:
		secret, ok := key.([]byte)
		return ok && len(secret) >= method.Hash.Size()
	case *jwt.SigningMethodRSA, *jwt.SigningMethodRSAPSS:
		pub, ok := key.(*rsa.PublicKey)
		return ok && pub != nil && pub.N != nil && pub.N.Sign() > 0 && pub.E > 1
	case *jwt.SigningMethodECDSA:
		pub, ok := key.(*ecdsa.PublicKey)
		return ok && pub != nil && pub.Curve != nil && pub.X != nil && pub.Y != nil &&
			pub.Curve.Params().BitSize == method.CurveBits && pub.Curve.IsOnCurve(pub.X, pub.Y)
	case *jwt.SigningMethodEd25519:
		pub, ok := key.(ed25519.PublicKey)
		return ok && len(pub) == ed25519.PublicKeySize
	default:
		return false
	}
}

func nilClaims(claims jwt.Claims) bool {
	value := reflect.ValueOf(claims)
	switch value.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return value.IsNil()
	default:
		return false
	}
}

func tokenLookup(spec string) (func(fiber.Ctx) string, error) {
	if spec == "" {
		spec = "header:Authorization"
	}
	source, name, ok := strings.Cut(spec, ":")
	if !ok || strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("goauth: invalid TokenLookup %q", spec)
	}
	switch source {
	case "header":
		if strings.EqualFold(name, "Authorization") {
			return func(c fiber.Ctx) string {
				parts := strings.Fields(c.Get(name))
				if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
					return parts[1]
				}
				return ""
			}, nil
		}
		return func(c fiber.Ctx) string { return c.Get(name) }, nil
	case "cookie":
		return func(c fiber.Ctx) string { return c.Cookies(name) }, nil
	case "query":
		return func(c fiber.Ctx) string { return c.Query(name) }, nil
	default:
		return nil, fmt.Errorf("goauth: invalid TokenLookup source %q", source)
	}
}
