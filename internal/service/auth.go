package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pichead/backend-challenge/internal/domain"
)

const (
	refreshTokenBytes = 32
	familyIDBytes     = 16

	// DefaultRefreshTTL is how long a refresh token stays valid.
	DefaultRefreshTTL = 7 * 24 * time.Hour
)

// TokenPair is what a successful login or refresh returns.
type TokenPair struct {
	AccessToken      string
	AccessExpiresAt  time.Time
	RefreshToken     string
	RefreshExpiresAt time.Time
}

// AuthService implements login, refresh-token rotation and logout.
type AuthService struct {
	users      *UserService
	issuer     TokenIssuer
	store      RefreshTokenStore
	clock      Clock
	refreshTTL time.Duration
	random     io.Reader // crypto/rand in production; replaceable in tests
}

func NewAuthService(users *UserService, issuer TokenIssuer, store RefreshTokenStore, clock Clock, refreshTTL time.Duration) *AuthService {
	return &AuthService{
		users:      users,
		issuer:     issuer,
		store:      store,
		clock:      clock,
		refreshTTL: refreshTTL,
		random:     rand.Reader,
	}
}

// Login checks the credentials and starts a new token family.
func (s *AuthService) Login(ctx context.Context, email, password string) (TokenPair, error) {
	u, err := s.users.Authenticate(ctx, email, password)
	if err != nil {
		return TokenPair{}, err
	}
	familyID, err := s.randomString(familyIDBytes, hex.EncodeToString)
	if err != nil {
		return TokenPair{}, err
	}
	return s.issuePair(ctx, u.ID, familyID)
}

// Refresh exchanges a refresh token for a new pair and revokes the old token.
//
// A token that is already revoked is being used a second time, which means it
// may have been stolen. The whole family is then revoked, so the thief and the
// real owner are both signed out.
func (s *AuthService) Refresh(ctx context.Context, refreshToken string) (TokenPair, error) {
	if refreshToken == "" {
		return TokenPair{}, domain.ErrInvalidRefreshToken
	}
	hash := hashRefreshToken(refreshToken)

	t, err := s.store.GetByHash(ctx, hash)
	if errors.Is(err, domain.ErrNotFound) {
		return TokenPair{}, domain.ErrInvalidRefreshToken
	}
	if err != nil {
		return TokenPair{}, fmt.Errorf("find refresh token: %w", err)
	}

	now := s.clock.Now()
	if t.RevokedAt != nil {
		return TokenPair{}, s.reuseDetected(ctx, t.FamilyID, now)
	}
	if !now.Before(t.ExpiresAt) {
		return TokenPair{}, domain.ErrInvalidRefreshToken
	}

	// A deleted user must not be able to keep refreshing.
	if _, err := s.users.Get(ctx, t.UserID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return TokenPair{}, s.reuseDetected(ctx, t.FamilyID, now)
		}
		return TokenPair{}, err
	}

	// Atomic: when two requests present the same token, only one wins.
	won, err := s.store.Revoke(ctx, hash, now)
	if err != nil {
		return TokenPair{}, fmt.Errorf("revoke refresh token: %w", err)
	}
	if !won {
		return TokenPair{}, s.reuseDetected(ctx, t.FamilyID, now)
	}
	return s.issuePair(ctx, t.UserID, t.FamilyID)
}

// Logout revokes the whole family of the given refresh token. It is idempotent:
// an unknown or empty token is not an error, so it reveals nothing.
func (s *AuthService) Logout(ctx context.Context, refreshToken string) error {
	if refreshToken == "" {
		return nil
	}
	t, err := s.store.GetByHash(ctx, hashRefreshToken(refreshToken))
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find refresh token: %w", err)
	}
	if err := s.store.RevokeFamily(ctx, t.FamilyID, s.clock.Now()); err != nil {
		return fmt.Errorf("revoke token family: %w", err)
	}
	return nil
}

// VerifyAccessToken returns the user ID in a valid access token.
func (s *AuthService) VerifyAccessToken(token string) (string, error) {
	return s.issuer.Verify(token)
}

// reuseDetected revokes the family and returns the error to hand back to the caller.
func (s *AuthService) reuseDetected(ctx context.Context, familyID string, now time.Time) error {
	if err := s.store.RevokeFamily(ctx, familyID, now); err != nil {
		return fmt.Errorf("revoke token family: %w", err)
	}
	return domain.ErrInvalidRefreshToken
}

// issuePair creates an access token and a new refresh token in the given family.
// The refresh record is stored last, so a failure never leaves a usable token unsaved.
func (s *AuthService) issuePair(ctx context.Context, userID, familyID string) (TokenPair, error) {
	access, accessExp, err := s.issuer.Issue(userID)
	if err != nil {
		return TokenPair{}, fmt.Errorf("issue access token: %w", err)
	}
	raw, err := s.randomString(refreshTokenBytes, base64.RawURLEncoding.EncodeToString)
	if err != nil {
		return TokenPair{}, err
	}
	refreshExp := s.clock.Now().Add(s.refreshTTL)

	err = s.store.Create(ctx, domain.RefreshToken{
		TokenHash: hashRefreshToken(raw),
		FamilyID:  familyID,
		UserID:    userID,
		ExpiresAt: refreshExp,
	})
	if err != nil {
		return TokenPair{}, fmt.Errorf("store refresh token: %w", err)
	}
	return TokenPair{
		AccessToken:      access,
		AccessExpiresAt:  accessExp,
		RefreshToken:     raw,
		RefreshExpiresAt: refreshExp,
	}, nil
}

func (s *AuthService) randomString(n int, encode func([]byte) string) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(s.random, b); err != nil {
		return "", fmt.Errorf("generate random bytes: %w", err)
	}
	return encode(b), nil
}

// hashRefreshToken is what gets stored. The token is already 256 random bits,
// so a fast hash is enough (unlike passwords, it cannot be guessed offline).
func hashRefreshToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
