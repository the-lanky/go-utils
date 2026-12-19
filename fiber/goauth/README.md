# goauth

Verify and sign JWTs, read typed claims, and protect Fiber routes with role checks.

`github.com/the-lanky/go-utils/v3/fiber/goauth`

Mount the JWT middleware before role checks. A missing or invalid token
returns HTTP 401. A valid token without every required role returns HTTP 403.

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
```

With goerror's handler (or goapp), the responses are:

| Request | Response |
|---|---|
| token with role `reader` | `200 {"id":"u1","tenant":"acme"}` |
| valid token, no `reader` role | `403 {"message":"Forbidden","data":null,"code":0,"type":"Forbidden"}` |
| no token, or a bad one | `401 {"message":"Unauthorized","data":null,"code":0,"type":"Unauthorized"}` |

## Config

| Field | Meaning |
|---|---|
| `Secret` | HMAC key. HMAC defaults to HS256, and the secret must be at least as long as the hash (32 bytes for HS256). |
| `PublicKey` | parsed RSA, ECDSA or Ed25519 public key for asymmetric verification. Set `Secret` or `PublicKey`, not both. |
| `Algorithms` | accepted algorithms. Required with `PublicKey`. |
| `Issuer` | required `iss`, when set |
| `Audience` | required `aud` entry, when set (one value) |
| `Leeway` | clock skew allowed for `exp`, `nbf` and `iat` |
| `TokenLookup` | `header:X-Token`, `cookie:session` or `query:token` for a raw token. Default: `Authorization: Bearer <token>`. |
| `AllowMissingExpiration` | accept tokens without `exp` (they are rejected by default) |
| `Claims` | factory returning a fresh claims value per request. Default: `jwt.MapClaims`. |

Asymmetric verification needs an explicit algorithm allowlist:

```go
auth, err := goauth.JWT(goauth.Config{
	PublicKey:  pub, // ed25519.PublicKey, *rsa.PublicKey or *ecdsa.PublicKey
	Algorithms: []string{"EdDSA"},
})
```

## Claims and roles

- `Claims[T](c)` reads the verified claims in a handler. Without a `Claims`
  factory, use `Claims[jwt.MapClaims](c)`.
- `ClaimsFrom[T](ctx)` reads them from a standard context, for code below the
  handler.
- The subject is added to [context logs](../../gologger/README.md#request-context)
  as `userId`.
- `RequireRoles(roles...)` requires every listed role. It reads `roles` from
  `jwt.MapClaims` or from any claims type with `GetRoles() []string`, which
  types that embed `goauth.RoleClaims` have.
- `Sign(claims, SignConfig{Algorithm, Key})` issues a token. Use a `[]byte`
  for HMAC or the matching private key for asymmetric algorithms.

Tokens are bearer secrets: `Authorization` and `Cookie` headers are masked in
the HTTP logs. If you read tokens from another header, add it with
`gologger.RedactHeaders`.
