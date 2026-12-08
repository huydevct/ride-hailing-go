// Package identity issues and verifies the bearer tokens riders and drivers use.
//
// Tokens are stateless HS256 JWTs so the location socket can authenticate
// tens of thousands of drivers without a database round trip...
package identity

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

type Role string

const (
	RoleRider  Role = "rider"
	RoleDriver Role = "driver"
)

type Claims struct {
	Role Role   `json:"role"`
	City string `json:"city"`
	jwt.RegisteredClaims
}

func (c Claims) SubjectID() int64 {
	id, _ := strconv.ParseInt(c.Subject, 10, 64)

	return id
}

// Issue signs a token for a rider or driver.
func Issue(ctx context.Context, role Role, id int64, ttl time.Duration) (string, error) {
	svc := services.From(ctx)
	now := date.Now(ctx)

	claims := Claims{
		Role: role,
		City: svc.City,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(id, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(svc.JWTSecret)
}

// Parse verifies a token and checks it was issued for role.
func Parse(ctx context.Context, token string, role Role) (Claims, error) {
	var claims Claims

	_, err := jwt.ParseWithClaims(token, &claims, func(*jwt.Token) (any, error) {
		return services.From(ctx).JWTSecret, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(func() time.Time { return date.Now(ctx) }))
	if err != nil {
		return Claims{}, fmt.Errorf("parse token: %w", err)
	}
	if claims.Role != role {
		return Claims{}, errors.New("token was issued for another role")
	}

	return claims, nil
}

// Rider is the request guard for rider routes.
func Rider(r *web.Request) (*models.Rider, error) {
	claims, ok := bearer(r, RoleRider)
	if !ok {
		return nil, nil
	}

	rider, err := model.Find[models.Rider](r, claims.SubjectID())

	return auth.Found(&rider, err)
}

// Driver is the request guard for driver routes.
func Driver(r *web.Request) (*models.Driver, error) {
	claims, ok := bearer(r, RoleDriver)
	if !ok {
		return nil, nil
	}

	driver, err := model.Find[models.Driver](r, claims.SubjectID())

	return auth.Found(&driver, err)
}

func bearer(r *web.Request, role Role) (Claims, bool) {
	token := r.BearerToken()
	if token == "" {
		return Claims{}, false
	}
	claims, err := Parse(r, token, role)

	return claims, err == nil
}

// Internal guards the service-to-service routes. With INTERNAL_TOKEN unset
// they stay closed, so a forgotten secret never exposes them.
type Internal struct{}

func (Internal) Handle(r *web.Request, next web.Next) *web.Response {
	expected := services.From(r).InternalToken
	if expected == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Token")), []byte(expected)) != 1 {
		return web.Abort(http.StatusUnauthorized)
	}

	return next(r)
}
