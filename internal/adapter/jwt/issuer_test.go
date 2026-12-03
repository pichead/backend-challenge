package jwt

import (
	"errors"
	"strings"
	"testing"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"

	"github.com/pichead/backend-challenge/internal/domain"
)

const (
	testSecret  = "0123456789abcdef0123456789abcdef"
	otherSecret = "fedcba9876543210fedcba9876543210"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTestIssuer(t *testing.T, secret string, c *clock) *Issuer {
	t.Helper()
	i, err := NewIssuer(secret, 15*time.Minute, c.now)
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}
	return i
}

func TestNewIssuerRejectsBadSettings(t *testing.T) {
	c := &clock{t0}
	if _, err := NewIssuer("short", time.Minute, c.now); err == nil {
		t.Error("short secret accepted")
	}
	if _, err := NewIssuer(testSecret, 0, c.now); err == nil {
		t.Error("zero ttl accepted")
	}
}

func TestIssueAndVerifyRoundTrip(t *testing.T) {
	c := &clock{t0}
	i := newTestIssuer(t, testSecret, c)

	tok, exp, err := i.Issue("user-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := t0.Add(15 * time.Minute); !exp.Equal(want) {
		t.Errorf("expiry = %v, want %v", exp, want)
	}
	got, err := i.Verify(tok)
	if err != nil || got != "user-1" {
		t.Fatalf("Verify = %q, %v", got, err)
	}
}

func TestVerifyExpiry(t *testing.T) {
	c := &clock{t0}
	i := newTestIssuer(t, testSecret, c)
	tok, _, _ := i.Issue("u")

	c.t = t0.Add(15*time.Minute - time.Second)
	if _, err := i.Verify(tok); err != nil {
		t.Errorf("token rejected just before expiry: %v", err)
	}
	c.t = t0.Add(15 * time.Minute)
	if _, err := i.Verify(tok); !errors.Is(err, domain.ErrInvalidToken) {
		t.Errorf("token accepted at expiry, err = %v", err)
	}
}

func TestVerifyRejectsBadTokens(t *testing.T) {
	c := &clock{t0}
	i := newTestIssuer(t, testSecret, c)
	good, _, _ := i.Issue("u")

	sign := func(method gojwt.SigningMethod, claims gojwt.Claims, key any) string {
		s, err := gojwt.NewWithClaims(method, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	valid := gojwt.RegisteredClaims{Subject: "u", ExpiresAt: gojwt.NewNumericDate(t0.Add(time.Hour))}

	tests := []struct {
		name  string
		token string
	}{
		{"empty", ""},
		{"garbage", "not-a-jwt"},
		{"wrong secret", sign(gojwt.SigningMethodHS256, valid, []byte(otherSecret))},
		{"tampered payload", strings.Join([]string{
			strings.Split(good, ".")[0],
			strings.Split(sign(gojwt.SigningMethodHS256, valid, []byte(testSecret)), ".")[1],
			strings.Split(good, ".")[2],
		}, ".")},
		{"alg none", sign(gojwt.SigningMethodNone, valid, gojwt.UnsafeAllowNoneSignatureType)},
		{"alg HS384 (not pinned one)", sign(gojwt.SigningMethodHS384, valid, []byte(testSecret))},
		{"missing exp", sign(gojwt.SigningMethodHS256, gojwt.RegisteredClaims{Subject: "u"}, []byte(testSecret))},
		{"missing subject", sign(gojwt.SigningMethodHS256, gojwt.RegisteredClaims{ExpiresAt: gojwt.NewNumericDate(t0.Add(time.Hour))}, []byte(testSecret))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := i.Verify(tc.token); !errors.Is(err, domain.ErrInvalidToken) {
				t.Errorf("err = %v, want ErrInvalidToken", err)
			}
		})
	}
}
