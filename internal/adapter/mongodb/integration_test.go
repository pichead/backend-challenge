//go:build integration

// These tests need a real MongoDB. Run them with `make test-integration`, or set
// MONGO_TEST_URI yourself and run `go test -tags integration ./internal/adapter/mongodb/...`.
// Every test uses its own throw-away database, dropped at the end.
package mongodb_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/pichead/backend-challenge/internal/adapter/bcrypt"
	"github.com/pichead/backend-challenge/internal/adapter/jwt"
	"github.com/pichead/backend-challenge/internal/adapter/mongodb"
	"github.com/pichead/backend-challenge/internal/domain"
	"github.com/pichead/backend-challenge/internal/service"
)

var ctx = context.Background()

// newDB connects to a fresh database with the application indexes in place.
func newDB(t *testing.T) *mongo.Database {
	t.Helper()
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Fatal("MONGO_TEST_URI is not set; run `make test-integration`")
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	name := "bc_test_" + hex.EncodeToString(b[:])

	connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := mongodb.Connect(connectCtx, uri, name)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		_ = c.Database().Drop(ctx)
		_ = c.Close(ctx)
	})
	if err := mongodb.EnsureIndexes(ctx, c.Database()); err != nil {
		t.Fatalf("EnsureIndexes: %v", err)
	}
	return c.Database()
}

func newUser(t *testing.T, repo *mongodb.UserRepository, name, email string) domain.User {
	t.Helper()
	u, err := repo.Create(ctx, domain.User{Name: name, Email: email, PasswordHash: "hash-" + name})
	if err != nil {
		t.Fatalf("Create(%s): %v", email, err)
	}
	return u
}

func TestEnsureIndexes(t *testing.T) {
	db := newDB(t)
	// Calling it again must be harmless.
	if err := mongodb.EnsureIndexes(ctx, db); err != nil {
		t.Fatalf("second EnsureIndexes: %v", err)
	}

	users, err := db.Collection("users").Indexes().ListSpecifications(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var email bool
	for _, s := range users {
		if s.Name == "email_unique" && s.Unique != nil && *s.Unique {
			email = true
		}
	}
	if !email {
		t.Error("users.email unique index missing")
	}

	tokens, err := db.Collection("refresh_tokens").Indexes().ListSpecifications(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ttl bool
	for _, s := range tokens {
		if s.Name == "expires_at_ttl" && s.ExpireAfterSeconds != nil && *s.ExpireAfterSeconds == 0 {
			ttl = true
		}
	}
	if !ttl {
		t.Error("refresh_tokens.expires_at TTL index missing")
	}
}

func TestUserRepositoryCRUD(t *testing.T) {
	repo := mongodb.NewUserRepository(newDB(t))

	ann := newUser(t, repo, "Ann", "ann@example.com")
	bob := newUser(t, repo, "Bob", "bob@example.com")
	if ann.ID == "" || ann.ID == bob.ID {
		t.Fatalf("IDs not generated: %q %q", ann.ID, bob.ID)
	}
	if ann.CreatedAt.IsZero() || time.Since(ann.CreatedAt) > time.Minute {
		t.Errorf("CreatedAt = %v", ann.CreatedAt)
	}

	got, err := repo.GetByID(ctx, ann.ID)
	if err != nil || got != ann {
		t.Errorf("GetByID = %+v, %v; want %+v", got, err, ann)
	}
	got, err = repo.GetByEmail(ctx, "bob@example.com")
	if err != nil || got != bob {
		t.Errorf("GetByEmail = %+v, %v; want %+v", got, err, bob)
	}

	list, err := repo.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != ann.ID || list[1].ID != bob.ID {
		t.Errorf("List = %+v, %v", list, err)
	}
	if n, err := repo.Count(ctx); err != nil || n != 2 {
		t.Errorf("Count = %d, %v", n, err)
	}

	// Update changes name and email, keeps hash and creation time.
	ann.Name, ann.Email = "Ann B", "annb@example.com"
	upd, err := repo.Update(ctx, ann)
	if err != nil {
		t.Fatal(err)
	}
	if upd.Name != "Ann B" || upd.Email != "annb@example.com" || upd.PasswordHash != "hash-Ann" || !upd.CreatedAt.Equal(ann.CreatedAt) {
		t.Errorf("Update = %+v", upd)
	}
	if _, err := repo.GetByEmail(ctx, "ann@example.com"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("old email still found: %v", err)
	}

	if err := repo.Delete(ctx, ann.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByID(ctx, ann.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("deleted user found: %v", err)
	}
	if n, _ := repo.Count(ctx); n != 1 {
		t.Errorf("Count after delete = %d", n)
	}
}

func TestUserRepositoryNotFound(t *testing.T) {
	repo := mongodb.NewUserRepository(newDB(t))
	missing := "64b7f0c2a1b2c3d4e5f60718" // valid ObjectID, no such user

	for _, id := range []string{missing, "not-an-object-id", ""} {
		if _, err := repo.GetByID(ctx, id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("GetByID(%q) = %v", id, err)
		}
		if _, err := repo.Update(ctx, domain.User{ID: id, Name: "x", Email: "x@example.com"}); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Update(%q) = %v", id, err)
		}
		if err := repo.Delete(ctx, id); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("Delete(%q) = %v", id, err)
		}
	}
	if _, err := repo.GetByEmail(ctx, "nobody@example.com"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("GetByEmail = %v", err)
	}
	if list, err := repo.List(ctx); err != nil || list == nil || len(list) != 0 {
		t.Errorf("empty List = %#v, %v (want empty non-nil slice)", list, err)
	}
}

func TestUserRepositoryDuplicateEmail(t *testing.T) {
	repo := mongodb.NewUserRepository(newDB(t))
	ann := newUser(t, repo, "Ann", "ann@example.com")
	bob := newUser(t, repo, "Bob", "bob@example.com")

	if _, err := repo.Create(ctx, domain.User{Name: "Other", Email: "ann@example.com"}); !errors.Is(err, domain.ErrEmailTaken) {
		t.Errorf("Create duplicate = %v", err)
	}
	bob.Email = ann.Email
	if _, err := repo.Update(ctx, bob); !errors.Is(err, domain.ErrEmailTaken) {
		t.Errorf("Update to taken email = %v", err)
	}
	// Updating a user while keeping its own email is fine.
	if _, err := repo.Update(ctx, ann); err != nil {
		t.Errorf("Update with unchanged email: %v", err)
	}
}

func TestUserRepositoryConcurrentDuplicate(t *testing.T) {
	repo := mongodb.NewUserRepository(newDB(t))

	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.Create(ctx, domain.User{Name: "Race", Email: "race@example.com"})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)

	ok := 0
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, domain.ErrEmailTaken):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d creates succeeded, want exactly 1", ok)
	}
}

func newToken(hash, family string) domain.RefreshToken {
	return domain.RefreshToken{
		TokenHash: hash,
		FamilyID:  family,
		UserID:    "user-1",
		ExpiresAt: time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond),
	}
}

func TestRefreshTokenStore(t *testing.T) {
	store := mongodb.NewRefreshTokenStore(newDB(t))
	tok := newToken("h1", "fam-a")

	if _, err := store.GetByHash(ctx, "h1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetByHash before create = %v", err)
	}
	if err := store.Create(ctx, tok); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetByHash(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if got.FamilyID != "fam-a" || got.UserID != "user-1" || !got.ExpiresAt.Equal(tok.ExpiresAt) || got.RevokedAt != nil {
		t.Errorf("GetByHash = %+v", got)
	}
	if err := store.Create(ctx, tok); err == nil {
		t.Error("creating the same hash twice succeeded")
	}

	at := time.Now().UTC().Truncate(time.Millisecond)
	if ok, err := store.Revoke(ctx, "h1", at); err != nil || !ok {
		t.Fatalf("first Revoke = %v, %v", ok, err)
	}
	if ok, err := store.Revoke(ctx, "h1", at); err != nil || ok {
		t.Errorf("second Revoke = %v, %v; want false", ok, err)
	}
	if ok, err := store.Revoke(ctx, "unknown", at); err != nil || ok {
		t.Errorf("Revoke unknown = %v, %v; want false", ok, err)
	}
	got, _ = store.GetByHash(ctx, "h1")
	if got.RevokedAt == nil || !got.RevokedAt.Equal(at) {
		t.Errorf("RevokedAt = %v, want %v", got.RevokedAt, at)
	}
}

func TestRefreshTokenStoreRevokeFamily(t *testing.T) {
	store := mongodb.NewRefreshTokenStore(newDB(t))
	for _, tok := range []domain.RefreshToken{newToken("a1", "fam-a"), newToken("a2", "fam-a"), newToken("b1", "fam-b")} {
		if err := store.Create(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	first := time.Now().UTC().Truncate(time.Millisecond)
	if ok, _ := store.Revoke(ctx, "a1", first); !ok {
		t.Fatal("setup revoke failed")
	}

	later := first.Add(time.Minute)
	if err := store.RevokeFamily(ctx, "fam-a", later); err != nil {
		t.Fatal(err)
	}

	a1, _ := store.GetByHash(ctx, "a1")
	a2, _ := store.GetByHash(ctx, "a2")
	b1, _ := store.GetByHash(ctx, "b1")
	if a1.RevokedAt == nil || !a1.RevokedAt.Equal(first) {
		t.Errorf("already revoked token was overwritten: %v", a1.RevokedAt)
	}
	if a2.RevokedAt == nil {
		t.Error("family member not revoked")
	}
	if b1.RevokedAt != nil {
		t.Error("other family was revoked")
	}
}

func TestRefreshTokenStoreConcurrentRevoke(t *testing.T) {
	store := mongodb.NewRefreshTokenStore(newDB(t))
	if err := store.Create(ctx, newToken("race", "fam")); err != nil {
		t.Fatal(err)
	}

	const n = 20
	var wg sync.WaitGroup
	results := make(chan bool, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := store.Revoke(ctx, "race", time.Now())
			if err != nil {
				t.Error(err)
			}
			results <- ok
		}()
	}
	wg.Wait()
	close(results)

	won := 0
	for ok := range results {
		if ok {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d revokes won, want exactly 1", won)
	}
}

// TestAuthFlowOnMongo runs the real services on the real stores and a real HS256 issuer.
func TestAuthFlowOnMongo(t *testing.T) {
	db := newDB(t)
	users := service.NewUserService(mongodb.NewUserRepository(db), bcrypt.New(4))
	issuer, err := jwt.NewIssuer("0123456789abcdef0123456789abcdef", 15*time.Minute, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	auth := service.NewAuthService(users, issuer, mongodb.NewRefreshTokenStore(db), service.SystemClock{}, service.DefaultRefreshTTL)

	u, err := users.Register(ctx, service.RegisterInput{Name: "Ann", Email: "Ann@Example.com", Password: "password123"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := users.Register(ctx, service.RegisterInput{Name: "Dup", Email: "ann@example.com", Password: "password123"}); !errors.Is(err, domain.ErrEmailTaken) {
		t.Errorf("duplicate register = %v", err)
	}

	first, err := auth.Login(ctx, "ann@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if id, err := auth.VerifyAccessToken(first.AccessToken); err != nil || id != u.ID {
		t.Errorf("VerifyAccessToken = %q, %v", id, err)
	}
	if _, err := auth.Login(ctx, "ann@example.com", "wrong-password"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Errorf("bad password = %v", err)
	}

	second, err := auth.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	// Re-using the old token kills the family, including the newest token.
	if _, err := auth.Refresh(ctx, first.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("reuse = %v", err)
	}
	if _, err := auth.Refresh(ctx, second.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("family survived reuse: %v", err)
	}
}

func TestAuthConcurrentRefreshOnMongo(t *testing.T) {
	db := newDB(t)
	users := service.NewUserService(mongodb.NewUserRepository(db), bcrypt.New(4))
	issuer, _ := jwt.NewIssuer("0123456789abcdef0123456789abcdef", 15*time.Minute, time.Now)
	auth := service.NewAuthService(users, issuer, mongodb.NewRefreshTokenStore(db), service.SystemClock{}, service.DefaultRefreshTTL)

	if _, err := users.Register(ctx, service.RegisterInput{Name: "Ann", Email: "ann@example.com", Password: "password123"}); err != nil {
		t.Fatal(err)
	}
	p, err := auth.Login(ctx, "ann@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}

	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := auth.Refresh(ctx, p.RefreshToken)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)

	ok := 0
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, domain.ErrInvalidRefreshToken):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d refreshes succeeded, want exactly 1", ok)
	}
}
