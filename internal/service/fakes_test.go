package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/pichead/backend-challenge/internal/domain"
)

// fakeRepo is an in-memory UserRepository that enforces unique emails like the real index.
type fakeRepo struct {
	mu    sync.Mutex
	users map[string]domain.User
	seq   int
	err   error // when set, every call fails with it
}

func newFakeRepo() *fakeRepo { return &fakeRepo{users: map[string]domain.User{}} }

func (r *fakeRepo) emailTakenBy(email, exceptID string) bool {
	for id, u := range r.users {
		if u.Email == email && id != exceptID {
			return true
		}
	}
	return false
}

func (r *fakeRepo) Create(_ context.Context, u domain.User) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return domain.User{}, r.err
	}
	if r.emailTakenBy(u.Email, "") {
		return domain.User{}, domain.ErrEmailTaken
	}
	r.seq++
	u.ID = fmt.Sprintf("id-%d", r.seq)
	u.CreatedAt = time.Unix(int64(r.seq), 0).UTC()
	r.users[u.ID] = u
	return u, nil
}

func (r *fakeRepo) GetByID(_ context.Context, id string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return domain.User{}, r.err
	}
	u, ok := r.users[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}

func (r *fakeRepo) GetByEmail(_ context.Context, email string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return domain.User{}, r.err
	}
	for _, u := range r.users {
		if u.Email == email {
			return u, nil
		}
	}
	return domain.User{}, domain.ErrNotFound
}

func (r *fakeRepo) List(context.Context) ([]domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	out := make([]domain.User, 0, len(r.users))
	for _, u := range r.users {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *fakeRepo) Update(_ context.Context, u domain.User) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return domain.User{}, r.err
	}
	old, ok := r.users[u.ID]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	if r.emailTakenBy(u.Email, u.ID) {
		return domain.User{}, domain.ErrEmailTaken
	}
	old.Name, old.Email = u.Name, u.Email
	r.users[u.ID] = old
	return old, nil
}

func (r *fakeRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if _, ok := r.users[id]; !ok {
		return domain.ErrNotFound
	}
	delete(r.users, id)
	return nil
}

// fakeHasher is deterministic and instant; it can be told to fail.
type fakeHasher struct{ hashErr error }

func (h fakeHasher) Hash(p string) (string, error) {
	if h.hashErr != nil {
		return "", h.hashErr
	}
	return "hashed:" + p, nil
}

func (fakeHasher) Compare(hash, p string) error {
	if hash != "hashed:"+p {
		return errors.New("mismatch")
	}
	return nil
}

// fakeClock is a settable Clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// fakeIssuer makes tokens of the form "access.<userID>" and can be told to fail.
type fakeIssuer struct {
	clock    *fakeClock
	issueErr error
}

func (i fakeIssuer) Issue(userID string) (string, time.Time, error) {
	if i.issueErr != nil {
		return "", time.Time{}, i.issueErr
	}
	return "access." + userID, i.clock.Now().Add(15 * time.Minute), nil
}

func (fakeIssuer) Verify(token string) (string, error) {
	const prefix = "access."
	if len(token) <= len(prefix) || token[:len(prefix)] != prefix {
		return "", domain.ErrInvalidToken
	}
	return token[len(prefix):], nil
}

// fakeTokenStore is an in-memory RefreshTokenStore with atomic Revoke, like the real one must be.
type fakeTokenStore struct {
	mu        sync.Mutex
	tokens    map[string]domain.RefreshToken // by hash
	err       error                          // when set, every call fails with it
	createErr error                          // when set, only Create fails
}

func newFakeTokenStore() *fakeTokenStore {
	return &fakeTokenStore{tokens: map[string]domain.RefreshToken{}}
}

func (s *fakeTokenStore) Create(_ context.Context, t domain.RefreshToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if s.createErr != nil {
		return s.createErr
	}
	s.tokens[t.TokenHash] = t
	return nil
}

func (s *fakeTokenStore) GetByHash(_ context.Context, hash string) (domain.RefreshToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return domain.RefreshToken{}, s.err
	}
	t, ok := s.tokens[hash]
	if !ok {
		return domain.RefreshToken{}, domain.ErrNotFound
	}
	return t, nil
}

func (s *fakeTokenStore) Revoke(_ context.Context, hash string, at time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return false, s.err
	}
	t, ok := s.tokens[hash]
	if !ok || t.RevokedAt != nil {
		return false, nil
	}
	t.RevokedAt = &at
	s.tokens[hash] = t
	return true, nil
}

func (s *fakeTokenStore) RevokeFamily(_ context.Context, familyID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	for h, t := range s.tokens {
		if t.FamilyID == familyID && t.RevokedAt == nil {
			t.RevokedAt = &at
			s.tokens[h] = t
		}
	}
	return nil
}

// countActive returns how many records are not revoked.
func (s *fakeTokenStore) countActive() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, t := range s.tokens {
		if t.RevokedAt == nil {
			n++
		}
	}
	return n
}
