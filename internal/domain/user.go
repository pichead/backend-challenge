// Package domain holds the core types and errors. It imports no framework or driver.
package domain

import (
	"errors"
	"fmt"
	"time"
)

// User is a registered user. PasswordHash must never leave the service layer.
type User struct {
	ID           string
	Name         string
	Email        string
	PasswordHash string
	CreatedAt    time.Time
}

var (
	// ErrNotFound means no user matches the lookup.
	ErrNotFound = errors.New("user not found")
	// ErrEmailTaken means another user already owns the email.
	ErrEmailTaken = errors.New("email already registered")
	// ErrInvalidCredentials is the single error for any login failure,
	// so a caller cannot tell whether the email exists.
	ErrInvalidCredentials = errors.New("invalid email or password")
	// ErrInvalidToken means an access token is malformed, expired or not signed by us.
	ErrInvalidToken = errors.New("invalid access token")
	// ErrInvalidRefreshToken covers unknown, expired, revoked and re-used refresh
	// tokens alike, so a caller cannot tell which case it hit.
	ErrInvalidRefreshToken = errors.New("invalid refresh token")
)

// RefreshToken is the stored record of an issued refresh token. Only the
// SHA-256 hash of the token is kept, never the token itself.
// All tokens created by rotating one login share a FamilyID.
type RefreshToken struct {
	TokenHash string
	FamilyID  string
	UserID    string
	ExpiresAt time.Time
	RevokedAt *time.Time
}

// ValidationError describes one invalid input field.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid %s: %s", e.Field, e.Reason)
}
