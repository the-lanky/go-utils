# goauth

Verify and sign JWTs, read typed claims, and protect Fiber routes with role checks.

`github.com/the-lanky/go-utils/v3/fiber/goauth`

Mount JWT middleware before role checks. Missing or invalid tokens return
HTTP 401. A valid token missing any required role returns HTTP 403.

```go
package example

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/the-lanky/go-utils/v3/fiber/goauth"
)

type userClaims struct {
	goauth.RoleClaims
	Tenant string `json:"tenant"`
}

func registerUsers(app *fiber.App, secret []byte) error {
	auth, err := goauth.JWT(goauth.Config{
		Secret:   secret,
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

func signUserToken(secret []byte, id, tenant string) (string, error) {
	return goauth.Sign(userClaims{
		RoleClaims: goauth.RoleClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Subject:   id,
				Issuer:    "accounts",
				Audience:  jwt.ClaimStrings{"users-api"},
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
			},
			Roles: []string{"reader"},
		},
		Tenant: tenant,
	}, goauth.SignConfig{Algorithm: "HS256", Key: secret})
}
```

HMAC defaults to HS256, which requires a secret of at least 32 bytes.
Asymmetric verification takes a parsed public key and an explicit algorithm
allowlist. Expiration is required by default. Use `Issuer`, `Audience`,
and `Leeway` to configure claim checks. The default token source is
`Authorization: Bearer <token>`. To select a raw token from another source,
set `TokenLookup` to `header:X-Token`, `cookie:session`, or `query:token`.
When logging incoming requests, use `gologger.RedactHeaders` or
`gologger.RedactBodyKeys` for custom names that the default rules do not cover.

Without a claims factory, use `Claims[jwt.MapClaims](c)`. A custom factory
returns a fresh claims value for every request. Use `ClaimsFrom[T](ctx)` in
code that receives a standard context. The subject is available in context
logs as `userId`. Role checks support `jwt.MapClaims` and custom claims with
`GetRoles() []string`, including types that embed `goauth.RoleClaims`.
