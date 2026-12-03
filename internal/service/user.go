// Package service holds the business rules. It depends only on domain and ports.
package service

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/pichead/backend-challenge/internal/domain"
)

const (
	maxNameRunes     = 100
	minPasswordBytes = 8
	// bcrypt silently ignores bytes after the 72nd, so longer input is rejected.
	maxPasswordBytes = 72
)

// UserService implements the user use cases.
type UserService struct {
	repo   UserRepository
	hasher PasswordHasher
}

func NewUserService(repo UserRepository, hasher PasswordHasher) *UserService {
	return &UserService{repo: repo, hasher: hasher}
}

// RegisterInput is the data needed to create a user.
type RegisterInput struct {
	Name     string
	Email    string
	Password string
}

// UpdateInput changes the given fields; nil means "leave unchanged".
type UpdateInput struct {
	Name  *string
	Email *string
}

func (s *UserService) Register(ctx context.Context, in RegisterInput) (domain.User, error) {
	name, err := validateName(in.Name)
	if err != nil {
		return domain.User{}, err
	}
	email, err := validateEmail(in.Email)
	if err != nil {
		return domain.User{}, err
	}
	if err := validatePassword(in.Password); err != nil {
		return domain.User{}, err
	}

	hash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return domain.User{}, fmt.Errorf("hash password: %w", err)
	}

	// No "does the email exist?" pre-check: it would race with a concurrent
	// request. The repository's unique index is the source of truth and
	// reports domain.ErrEmailTaken.
	u, err := s.repo.Create(ctx, domain.User{Name: name, Email: email, PasswordHash: hash})
	if err != nil {
		return domain.User{}, fmt.Errorf("create user: %w", err)
	}
	return u, nil
}

func (s *UserService) Get(ctx context.Context, id string) (domain.User, error) {
	u, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return domain.User{}, fmt.Errorf("get user: %w", err)
	}
	return u, nil
}

func (s *UserService) List(ctx context.Context) ([]domain.User, error) {
	users, err := s.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return users, nil
}

func (s *UserService) Update(ctx context.Context, id string, in UpdateInput) (domain.User, error) {
	if in.Name == nil && in.Email == nil {
		return domain.User{}, &domain.ValidationError{Field: "body", Reason: "provide name or email"}
	}

	u, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return domain.User{}, fmt.Errorf("get user: %w", err)
	}
	if in.Name != nil {
		if u.Name, err = validateName(*in.Name); err != nil {
			return domain.User{}, err
		}
	}
	if in.Email != nil {
		if u.Email, err = validateEmail(*in.Email); err != nil {
			return domain.User{}, err
		}
	}

	u, err = s.repo.Update(ctx, u)
	if err != nil {
		return domain.User{}, fmt.Errorf("update user: %w", err)
	}
	return u, nil
}

func (s *UserService) Delete(ctx context.Context, id string) error {
	if err := s.repo.Delete(ctx, id); err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}

// Authenticate checks credentials and returns the user. Every credential
// failure maps to domain.ErrInvalidCredentials. Issuing tokens is a later layer.
func (s *UserService) Authenticate(ctx context.Context, email, password string) (domain.User, error) {
	u, err := s.repo.GetByEmail(ctx, normalizeEmail(email))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.User{}, domain.ErrInvalidCredentials
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("find user: %w", err)
	}
	if s.hasher.Compare(u.PasswordHash, password) != nil {
		return domain.User{}, domain.ErrInvalidCredentials
	}
	return u, nil
}

func normalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func validateName(n string) (string, error) {
	n = strings.TrimSpace(n)
	switch {
	case n == "":
		return "", &domain.ValidationError{Field: "name", Reason: "is required"}
	case utf8.RuneCountInString(n) > maxNameRunes:
		return "", &domain.ValidationError{Field: "name", Reason: fmt.Sprintf("must be at most %d characters", maxNameRunes)}
	}
	return n, nil
}

func validateEmail(e string) (string, error) {
	e = normalizeEmail(e)
	if e == "" {
		return "", &domain.ValidationError{Field: "email", Reason: "is required"}
	}
	// ParseAddress accepts "Bob <bob@x.com>"; require the bare address.
	addr, err := mail.ParseAddress(e)
	if err != nil || addr.Address != e {
		return "", &domain.ValidationError{Field: "email", Reason: "is not a valid email address"}
	}
	return e, nil
}

func validatePassword(p string) error {
	if len(p) < minPasswordBytes || len(p) > maxPasswordBytes {
		return &domain.ValidationError{
			Field:  "password",
			Reason: fmt.Sprintf("must be %d-%d bytes", minPasswordBytes, maxPasswordBytes),
		}
	}
	return nil
}
