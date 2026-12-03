package service

import (
	"context"

	"github.com/pichead/backend-challenge/internal/domain"
)

// UserRepository is the storage port, implemented by the MongoDB adapter.
// Implementations must return domain.ErrNotFound and domain.ErrEmailTaken.
type UserRepository interface {
	// Create stores u and returns it with ID and CreatedAt set.
	Create(ctx context.Context, u domain.User) (domain.User, error)
	GetByID(ctx context.Context, id string) (domain.User, error)
	GetByEmail(ctx context.Context, email string) (domain.User, error)
	List(ctx context.Context) ([]domain.User, error)
	// Update replaces name and email of the user with u.ID.
	Update(ctx context.Context, u domain.User) (domain.User, error)
	Delete(ctx context.Context, id string) error
}

// PasswordHasher is the hashing port (bcrypt in production).
type PasswordHasher interface {
	Hash(password string) (string, error)
	// Compare returns nil only when password matches hash.
	Compare(hash, password string) error
}
