package service

import (
	"context"
	"time"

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

// Clock supplies the current time, so tests can control it.
type Clock interface {
	Now() time.Time
}

// SystemClock is the production Clock.
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }

// TokenIssuer creates and checks access tokens (HS256 JWT in production).
type TokenIssuer interface {
	// Issue returns a signed token for userID and the time it expires.
	Issue(userID string) (token string, expiresAt time.Time, err error)
	// Verify returns the user ID inside a valid token, or domain.ErrInvalidToken.
	Verify(token string) (userID string, err error)
}

// RefreshTokenStore persists refresh token records (MongoDB in production).
type RefreshTokenStore interface {
	Create(ctx context.Context, t domain.RefreshToken) error
	// GetByHash returns domain.ErrNotFound when no record has that hash.
	GetByHash(ctx context.Context, hash string) (domain.RefreshToken, error)
	// Revoke sets RevokedAt on the record only if it is not revoked yet, as one
	// atomic step. It reports whether this call did it: false means the record
	// was already revoked (or is missing). Atomicity is what lets two concurrent
	// refreshes of the same token be told apart.
	Revoke(ctx context.Context, hash string, at time.Time) (bool, error)
	// RevokeFamily revokes every not-yet-revoked record of the family.
	RevokeFamily(ctx context.Context, familyID string, at time.Time) error
}
