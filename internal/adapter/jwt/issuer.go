// Package jwt implements service.TokenIssuer with HS256 JSON Web Tokens.
package jwt

import (
	"errors"
	"fmt"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"

	"github.com/pichead/backend-challenge/internal/domain"
)

const minSecretLen = 32

// Issuer signs and verifies access tokens with a shared secret.
type Issuer struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
	parser *gojwt.Parser
}

// NewIssuer builds an Issuer. now is the time source (time.Now in production).
func NewIssuer(secret string, ttl time.Duration, now func() time.Time) (*Issuer, error) {
	if len(secret) < minSecretLen {
		return nil, fmt.Errorf("jwt secret must be at least %d bytes", minSecretLen)
	}
	if ttl <= 0 {
		return nil, errors.New("jwt ttl must be positive")
	}
	return &Issuer{
		secret: []byte(secret),
		ttl:    ttl,
		now:    now,
		parser: gojwt.NewParser(
			// Pin the algorithm: this rejects "alg":"none" and algorithm-confusion tricks.
			gojwt.WithValidMethods([]string{gojwt.SigningMethodHS256.Alg()}),
			gojwt.WithExpirationRequired(),
			gojwt.WithTimeFunc(now),
		),
	}, nil
}

// Issue returns a token whose subject is userID.
func (i *Issuer) Issue(userID string) (string, time.Time, error) {
	now := i.now()
	exp := now.Add(i.ttl)
	claims := gojwt.RegisteredClaims{
		Subject:   userID,
		IssuedAt:  gojwt.NewNumericDate(now),
		ExpiresAt: gojwt.NewNumericDate(exp),
	}
	signed, err := gojwt.NewWithClaims(gojwt.SigningMethodHS256, claims).SignedString(i.secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign access token: %w", err)
	}
	return signed, exp, nil
}

// Verify checks signature, algorithm and expiry, and returns the subject.
// Every failure is reported as domain.ErrInvalidToken.
func (i *Issuer) Verify(token string) (string, error) {
	claims := &gojwt.RegisteredClaims{}
	_, err := i.parser.ParseWithClaims(token, claims, func(*gojwt.Token) (any, error) {
		return i.secret, nil
	})
	if err != nil || claims.Subject == "" {
		return "", domain.ErrInvalidToken
	}
	return claims.Subject, nil
}
