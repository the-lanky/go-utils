package goauth

import (
	"context"
	"slices"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
)

type claimsKey struct{}

func withClaims(ctx context.Context, claims jwt.Claims) context.Context {
	return context.WithValue(ctx, claimsKey{}, claims)
}

// RoleClaims holds registered JWT claims and a roles claim. Embed it in
// custom claims to make their roles available to RequireRoles.
type RoleClaims struct {
	jwt.RegisteredClaims
	Roles []string `json:"roles,omitempty"`
}

// GetRoles returns the roles from the token.
func (c RoleClaims) GetRoles() []string { return c.Roles }

// Claims gets verified claims of type T from the request.
func Claims[T jwt.Claims](c fiber.Ctx) (T, bool) {
	return ClaimsFrom[T](c.Context())
}

// ClaimsFrom gets verified claims of type T from a context.
func ClaimsFrom[T jwt.Claims](ctx context.Context) (T, bool) {
	claims, ok := ctx.Value(claimsKey{}).(T)
	return claims, ok
}

// RequireRoles allows authenticated requests with every listed role. It
// accepts the default MapClaims or custom claims with GetRoles() []string.
// Mount it after JWT.
func RequireRoles(required ...string) fiber.Handler {
	required = slices.Clone(required)
	return func(c fiber.Ctx) error {
		claims, ok := Claims[jwt.Claims](c)
		if !ok {
			return fiber.ErrUnauthorized
		}
		roles := claimRoles(claims)
		for _, role := range required {
			if !slices.Contains(roles, role) {
				return fiber.ErrForbidden
			}
		}
		return c.Next()
	}
}

func claimRoles(claims jwt.Claims) []string {
	switch claims := claims.(type) {
	case interface{ GetRoles() []string }:
		return claims.GetRoles()
	case jwt.MapClaims:
		raw, _ := claims["roles"].([]any)
		roles := make([]string, 0, len(raw))
		for _, item := range raw {
			role, ok := item.(string)
			if !ok {
				return nil
			}
			roles = append(roles, role)
		}
		return roles
	default:
		return nil
	}
}
