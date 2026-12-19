package goauth_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net/http/httptest"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/the-lanky/go-utils/v3/fiber/goauth"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"go.uber.org/zap"
)

type userClaims struct {
	goauth.RoleClaims
	Tenant string `json:"tenant"`
}

func registerUsers(app *fiber.App, secret []byte) error {
	auth, err := goauth.JWT(goauth.Config{
		Secret:   secret, // HS256 by default: at least 32 bytes
		Issuer:   "accounts",
		Audience: "users-api",
		Claims:   func() jwt.Claims { return new(userClaims) },
	})
	if err != nil {
		return err
	}
	users := app.Group("/users", auth, goauth.RequireRoles("reader"))
	users.Get("/me", func(c fiber.Ctx) error {
		claims, _ := goauth.Claims[*userClaims](c)
		return c.JSON(fiber.Map{"id": claims.Subject, "tenant": claims.Tenant})
	})
	return nil
}

func signUserToken(secret []byte, id, tenant string, roles ...string) (string, error) {
	return goauth.Sign(userClaims{
		RoleClaims: goauth.RoleClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Subject:   id,
				Issuer:    "accounts",
				Audience:  jwt.ClaimStrings{"users-api"},
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
			},
			Roles: roles,
		},
		Tenant: tenant,
	}, goauth.SignConfig{Algorithm: "HS256", Key: secret})
}

func Example() {
	secret := []byte("0123456789abcdef0123456789abcdef")
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(zap.NewNop())})
	if err := registerUsers(app, secret); err != nil {
		panic(err)
	}

	call := func(token string) {
		req := httptest.NewRequest("GET", "/users/me", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, _ := app.Test(req)
		body, _ := io.ReadAll(res.Body)
		fmt.Println(res.StatusCode, string(body))
	}

	reader, _ := signUserToken(secret, "u1", "acme", "reader")
	guest, _ := signUserToken(secret, "u2", "acme")
	call(reader)
	call(guest)
	call("")
	// Output:
	// 200 {"id":"u1","tenant":"acme"}
	// 403 {"message":"Forbidden","data":null,"code":0,"type":"Forbidden"}
	// 401 {"message":"Unauthorized","data":null,"code":0,"type":"Unauthorized"}
}

// Asymmetric keys need an explicit algorithm allowlist.
func ExampleJWT_publicKey() {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)

	auth, err := goauth.JWT(goauth.Config{
		PublicKey:  pub,
		Algorithms: []string{"EdDSA"},
	})
	if err != nil {
		panic(err)
	}
	_ = auth

	token, err := goauth.Sign(jwt.RegisteredClaims{
		Subject:   "u1",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}, goauth.SignConfig{Algorithm: "EdDSA", Key: priv})
	fmt.Println(err == nil && token != "")
	// Output: true
}
