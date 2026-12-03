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
)

// ValidationError describes one invalid input field.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid %s: %s", e.Field, e.Reason)
}
