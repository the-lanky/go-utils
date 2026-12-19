package goauth_test

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/the-lanky/go-utils/v3/fiber/goauth"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gomiddleware"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

var secret = []byte(strings.Repeat("a", 64))

type accountClaims struct {
	goauth.RoleClaims
	Account string `json:"account"`
}

func token(t *testing.T, claims jwt.Claims, algorithm string, key any) string {
	t.Helper()
	signed, err := goauth.Sign(claims, goauth.SignConfig{Algorithm: algorithm, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func status(t *testing.T, app *fiber.App, req *http.Request, want int) {
	t.Helper()
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("status = %d, want %d", res.StatusCode, want)
	}
}

func TestJWTClaimsAndRoles(t *testing.T) {
	core, entries := observer.New(zap.InfoLevel)
	log := zap.New(core)
	auth, err := goauth.JWT(goauth.Config{
		Secret: secret, Audience: "api", Issuer: "accounts",
		Claims: func() jwt.Claims { return new(accountClaims) },
	})
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(log)})
	app.Use(gomiddleware.RequestID(), auth, goauth.RequireRoles("reader", "staff"))
	app.Get("/", func(c fiber.Ctx) error {
		claims, ok := goauth.Claims[*accountClaims](c)
		fromCtx, found := goauth.ClaimsFrom[*accountClaims](c.Context())
		if !ok || !found || claims != fromCtx || claims.Account != "acme" {
			t.Fatalf("claims = %+v, context claims = %+v", claims, fromCtx)
		}
		gologger.FromContext(c.Context(), log).Info("handler")
		return c.SendStatus(http.StatusNoContent)
	})
	valid := accountClaims{
		RoleClaims: goauth.RoleClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Subject: "user-42", Issuer: "accounts", Audience: jwt.ClaimStrings{"api"},
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			},
			Roles: []string{"reader", "staff"},
		},
		Account: "acme",
	}
	tests := []struct {
		name      string
		change    func(*accountClaims)
		algorithm string
		key       []byte
		want      int
	}{
		{name: "valid", want: 204},
		{name: "missing role", change: func(c *accountClaims) { c.Roles = []string{"reader"} }, want: 403},
		{name: "wrong issuer", change: func(c *accountClaims) { c.Issuer = "other" }, want: 401},
		{name: "wrong audience", change: func(c *accountClaims) { c.Audience = jwt.ClaimStrings{"other"} }, want: 401},
		{name: "missing expiration", change: func(c *accountClaims) { c.ExpiresAt = nil }, want: 401},
		{name: "expired", change: func(c *accountClaims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute)) }, want: 401},
		{name: "not active", change: func(c *accountClaims) { c.NotBefore = jwt.NewNumericDate(time.Now().Add(time.Hour)) }, want: 401},
		{name: "algorithm outside allowlist", algorithm: "HS384", want: 401},
		{name: "different key", key: []byte(strings.Repeat("b", 64)), want: 401},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims := valid
			if tt.change != nil {
				tt.change(&claims)
			}
			algorithm, key := tt.algorithm, tt.key
			if algorithm == "" {
				algorithm = "HS256"
			}
			if key == nil {
				key = secret
			}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "bearer "+token(t, &claims, algorithm, key))
			req.Header.Set("X-Request-ID", "request-01")
			status(t, app, req, tt.want)
		})
	}
	for _, header := range []string{"", "Basic abc", "Bearer invalid", "Bearer one two"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", header)
		status(t, app, req, 401)
	}
	logs := entries.FilterMessage("handler").All()
	if len(logs) != 1 {
		t.Fatalf("handler entries = %d", len(logs))
	}
	fields := logs[0].ContextMap()
	if fields["userId"] != "user-42" || fields["requestId"] != "request-01" {
		t.Fatalf("fields = %v", fields)
	}
}

func TestJWTTokenSources(t *testing.T) {
	signed := token(t, jwt.MapClaims{"roles": []string{"admin"}}, "HS256", secret)
	for _, source := range []string{"header:X-Token", "cookie:session", "query:token"} {
		t.Run(source, func(t *testing.T) {
			auth, err := goauth.JWT(goauth.Config{
				Secret: secret, TokenLookup: source, AllowMissingExpiration: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			app := fiber.New()
			app.Use(auth, goauth.RequireRoles("admin"))
			app.Get("/", func(c fiber.Ctx) error {
				return c.SendStatus(204)
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+signed)
			status(t, app, req, 401)
			switch source {
			case "header:X-Token":
				req.Header.Set("X-Token", signed)
			case "cookie:session":
				req.AddCookie(&http.Cookie{Name: "session", Value: signed})
			case "query:token":
				req = httptest.NewRequest(http.MethodGet, "/?token="+signed, nil)
			}
			status(t, app, req, 204)
		})
	}
}

func TestJWTWithPublicKey(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := goauth.JWT(goauth.Config{
		PublicKey: public, Algorithms: []string{"EdDSA"}, Leeway: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	app.Use(auth)
	app.Get("/", func(c fiber.Ctx) error { return c.SendStatus(204) })
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	claims := jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(-10 * time.Second))}
	req.Header.Set("Authorization", "Bearer "+token(t, claims, "EdDSA", private))
	status(t, app, req, 204)
}

func TestJWTRejectsInvalidConfiguration(t *testing.T) {
	for _, cfg := range []goauth.Config{
		{}, {Secret: []byte("short")}, {Secret: secret, PublicKey: "key"},
		{Secret: secret, Algorithms: []string{"none"}},
		{Secret: secret, Algorithms: []string{"RS256"}},
		{Secret: secret, TokenLookup: "body:token"},
		{PublicKey: ed25519.PublicKey(make([]byte, ed25519.PublicKeySize))},
	} {
		if _, err := goauth.JWT(cfg); err == nil {
			t.Error("JWT accepted invalid configuration")
		}
	}
	if _, err := goauth.Sign(jwt.MapClaims{}, goauth.SignConfig{Algorithm: "none"}); err == nil {
		t.Fatal("Sign accepted an unsigned token configuration")
	}
}
