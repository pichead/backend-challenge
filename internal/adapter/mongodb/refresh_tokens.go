package mongodb

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/pichead/backend-challenge/internal/domain"
	"github.com/pichead/backend-challenge/internal/service"
)

var _ service.RefreshTokenStore = (*RefreshTokenStore)(nil)

const refreshTokensCollection = "refresh_tokens"

// refreshTokenDoc is the stored shape of a refresh token. The token hash is the
// _id, which gives uniqueness and fast lookup without a second index.
type refreshTokenDoc struct {
	TokenHash string     `bson:"_id"`
	FamilyID  string     `bson:"family_id"`
	UserID    string     `bson:"user_id"`
	ExpiresAt time.Time  `bson:"expires_at"`
	RevokedAt *time.Time `bson:"revoked_at,omitempty"`
}

// RefreshTokenStore implements service.RefreshTokenStore.
type RefreshTokenStore struct {
	coll *mongo.Collection
}

func NewRefreshTokenStore(db *mongo.Database) *RefreshTokenStore {
	return &RefreshTokenStore{coll: db.Collection(refreshTokensCollection)}
}

func (s *RefreshTokenStore) Create(ctx context.Context, t domain.RefreshToken) error {
	doc := refreshTokenDoc{
		TokenHash: t.TokenHash,
		FamilyID:  t.FamilyID,
		UserID:    t.UserID,
		ExpiresAt: t.ExpiresAt.UTC(),
		RevokedAt: t.RevokedAt,
	}
	if _, err := s.coll.InsertOne(ctx, doc); err != nil {
		return fmt.Errorf("mongodb insert refresh token: %w", err)
	}
	return nil
}

func (s *RefreshTokenStore) GetByHash(ctx context.Context, hash string) (domain.RefreshToken, error) {
	var doc refreshTokenDoc
	err := s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: hash}}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return domain.RefreshToken{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.RefreshToken{}, fmt.Errorf("mongodb find refresh token: %w", err)
	}
	return domain.RefreshToken{
		TokenHash: doc.TokenHash,
		FamilyID:  doc.FamilyID,
		UserID:    doc.UserID,
		ExpiresAt: doc.ExpiresAt,
		RevokedAt: doc.RevokedAt,
	}, nil
}

// Revoke is atomic: the filter only matches a record that is not revoked yet, and
// MongoDB applies a single-document update as one step, so of any number of
// concurrent calls exactly one sees MatchedCount == 1.
func (s *RefreshTokenStore) Revoke(ctx context.Context, hash string, at time.Time) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: hash}, {Key: "revoked_at", Value: nil}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "revoked_at", Value: at.UTC()}}}},
	)
	if err != nil {
		return false, fmt.Errorf("mongodb revoke refresh token: %w", err)
	}
	return res.MatchedCount == 1, nil
}

func (s *RefreshTokenStore) RevokeFamily(ctx context.Context, familyID string, at time.Time) error {
	_, err := s.coll.UpdateMany(ctx,
		bson.D{{Key: "family_id", Value: familyID}, {Key: "revoked_at", Value: nil}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "revoked_at", Value: at.UTC()}}}},
	)
	if err != nil {
		return fmt.Errorf("mongodb revoke token family: %w", err)
	}
	return nil
}
