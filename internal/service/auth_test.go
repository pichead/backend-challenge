package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pichead/backend-challenge/internal/domain"
)

type authEnv struct {
	auth  *AuthService
	users *UserService
	repo  *fakeRepo
	store *fakeTokenStore
	clock *fakeClock
	user  domain.User
}

func newAuthEnv(t *testing.T) *authEnv {
	t.Helper()
	users, repo := newSvc()
	clock := newFakeClock()
	store := newFakeTokenStore()
	auth := NewAuthService(users, fakeIssuer{clock: clock}, store, clock, DefaultRefreshTTL)
	return &authEnv{auth: auth, users: users, repo: repo, store: store, clock: clock,
		user: register(t, users, "Ann", "ann@example.com")}
}

func (e *authEnv) login(t *testing.T) TokenPair {
	t.Helper()
	p, err := e.auth.Login(ctx, "ann@example.com", "password123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	return p
}

func TestLogin(t *testing.T) {
	e := newAuthEnv(t)

	p, err := e.auth.Login(ctx, "  ANN@example.com ", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if p.AccessToken != "access."+e.user.ID {
		t.Errorf("access token = %q", p.AccessToken)
	}
	if want := e.clock.Now().Add(15 * time.Minute); !p.AccessExpiresAt.Equal(want) {
		t.Errorf("access expiry = %v, want %v", p.AccessExpiresAt, want)
	}
	if want := e.clock.Now().Add(DefaultRefreshTTL); !p.RefreshExpiresAt.Equal(want) {
		t.Errorf("refresh expiry = %v, want %v", p.RefreshExpiresAt, want)
	}

	// 32 random bytes in unpadded base64url is 43 characters.
	if len(p.RefreshToken) != 43 {
		t.Errorf("refresh token length = %d, want 43", len(p.RefreshToken))
	}
	// Only the hash is stored, never the token.
	if len(e.store.tokens) != 1 {
		t.Fatalf("stored %d tokens, want 1", len(e.store.tokens))
	}
	stored, ok := e.store.tokens[hashRefreshToken(p.RefreshToken)]
	if !ok {
		t.Fatal("no record stored under the hash of the refresh token")
	}
	if stored.TokenHash == p.RefreshToken || stored.UserID != e.user.ID || stored.FamilyID == "" || stored.RevokedAt != nil {
		t.Errorf("bad record: %+v", stored)
	}
}

func TestLoginTokensAreUnique(t *testing.T) {
	e := newAuthEnv(t)
	a, b := e.login(t), e.login(t)
	if a.RefreshToken == b.RefreshToken {
		t.Error("two logins produced the same refresh token")
	}
	var fams []string
	for _, tok := range e.store.tokens {
		fams = append(fams, tok.FamilyID)
	}
	if len(fams) != 2 || fams[0] == fams[1] {
		t.Errorf("each login must start its own family, got %v", fams)
	}
}

func TestLoginFailures(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name    string
		mutate  func(*authEnv)
		email   string
		pass    string
		wantErr error
	}{
		{"wrong password", func(*authEnv) {}, "ann@example.com", "wrong-password", domain.ErrInvalidCredentials},
		{"unknown email", func(*authEnv) {}, "who@example.com", "password123", domain.ErrInvalidCredentials},
		{"repo failure", func(e *authEnv) { e.repo.err = boom }, "ann@example.com", "password123", boom},
		{"issuer failure", func(e *authEnv) {
			e.auth.issuer = fakeIssuer{clock: e.clock, issueErr: boom}
		}, "ann@example.com", "password123", boom},
		{"store failure", func(e *authEnv) { e.store.createErr = boom }, "ann@example.com", "password123", boom},
		{"random failure", func(e *authEnv) { e.auth.random = strings.NewReader("") }, "ann@example.com", "password123", errors.New("generate random bytes")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newAuthEnv(t)
			tc.mutate(e)
			p, err := e.auth.Login(ctx, tc.email, tc.pass)
			if err == nil {
				t.Fatal("expected an error")
			}
			if errors.Is(tc.wantErr, domain.ErrInvalidCredentials) || errors.Is(tc.wantErr, boom) {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("err = %v, want %v", err, tc.wantErr)
				}
			} else if !strings.Contains(err.Error(), tc.wantErr.Error()) {
				t.Errorf("err = %v, want it to mention %q", err, tc.wantErr)
			}
			if p != (TokenPair{}) {
				t.Errorf("tokens returned on failure: %+v", p)
			}
			if len(e.store.tokens) != 0 {
				t.Error("a record was stored on failure")
			}
		})
	}
}

func TestRefreshRotates(t *testing.T) {
	e := newAuthEnv(t)
	first := e.login(t)
	e.clock.Advance(time.Minute)

	second, err := e.auth.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	if second.RefreshToken == first.RefreshToken || second.AccessToken == "" {
		t.Errorf("not rotated: %+v", second)
	}
	if want := e.clock.Now().Add(DefaultRefreshTTL); !second.RefreshExpiresAt.Equal(want) {
		t.Errorf("new refresh expiry = %v, want %v", second.RefreshExpiresAt, want)
	}

	old := e.store.tokens[hashRefreshToken(first.RefreshToken)]
	cur := e.store.tokens[hashRefreshToken(second.RefreshToken)]
	if old.RevokedAt == nil {
		t.Error("old token was not revoked")
	}
	if cur.RevokedAt != nil || cur.FamilyID != old.FamilyID || cur.UserID != e.user.ID {
		t.Errorf("new record wrong: old=%+v new=%+v", old, cur)
	}

	// The new token can be rotated again.
	if _, err := e.auth.Refresh(ctx, second.RefreshToken); err != nil {
		t.Errorf("second rotation failed: %v", err)
	}
}

func TestRefreshInvalid(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)

	if _, err := e.auth.Refresh(ctx, ""); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("empty token: %v", err)
	}
	if _, err := e.auth.Refresh(ctx, "unknown-token"); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("unknown token: %v", err)
	}

	e.clock.Advance(DefaultRefreshTTL) // exactly at expiry
	if _, err := e.auth.Refresh(ctx, p.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("expired token: %v", err)
	}
}

func TestRefreshJustBeforeExpiry(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)
	e.clock.Advance(DefaultRefreshTTL - time.Second)
	if _, err := e.auth.Refresh(ctx, p.RefreshToken); err != nil {
		t.Errorf("token rejected before expiry: %v", err)
	}
}

func TestRefreshReuseRevokesFamily(t *testing.T) {
	e := newAuthEnv(t)
	first := e.login(t)
	second, err := e.auth.Refresh(ctx, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}

	// An attacker (or a buggy client) presents the old token again.
	if _, err := e.auth.Refresh(ctx, first.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Fatalf("reuse err = %v", err)
	}
	// The legitimate newest token is now dead too.
	if _, err := e.auth.Refresh(ctx, second.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("family survived reuse: %v", err)
	}
	if n := e.store.countActive(); n != 0 {
		t.Errorf("%d tokens still active", n)
	}
}

func TestRefreshReuseLeavesOtherFamiliesAlone(t *testing.T) {
	e := newAuthEnv(t)
	phone := e.login(t)
	laptop := e.login(t)

	if _, err := e.auth.Refresh(ctx, phone.RefreshToken); err != nil {
		t.Fatal(err)
	}
	// Reusing the phone's old token kills the phone family only.
	if _, err := e.auth.Refresh(ctx, phone.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Fatalf("reuse err = %v", err)
	}

	if _, err := e.auth.Refresh(ctx, laptop.RefreshToken); err != nil {
		t.Errorf("another login was signed out: %v", err)
	}
}

func TestRefreshConcurrentUseOfOneToken(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)

	const n = 20
	var wg sync.WaitGroup
	results := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.auth.Refresh(ctx, p.RefreshToken)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	ok := 0
	for err := range results {
		if err == nil {
			ok++
		} else if !errors.Is(err, domain.ErrInvalidRefreshToken) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d refreshes succeeded, want exactly 1", ok)
	}
}

func TestRefreshAfterUserDeleted(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)
	if err := e.users.Delete(ctx, e.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.Refresh(ctx, p.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("err = %v", err)
	}
	if n := e.store.countActive(); n != 0 {
		t.Errorf("%d tokens still active for a deleted user", n)
	}
}

func TestRefreshInfrastructureErrors(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name   string
		mutate func(*authEnv)
	}{
		{"store down", func(e *authEnv) { e.store.err = boom }},
		{"user lookup fails", func(e *authEnv) { e.repo.err = boom }},
		{"new record not stored", func(e *authEnv) { e.store.createErr = boom }},
		{"issuer fails", func(e *authEnv) { e.auth.issuer = fakeIssuer{clock: e.clock, issueErr: boom} }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newAuthEnv(t)
			p := e.login(t)
			tc.mutate(e)
			_, err := e.auth.Refresh(ctx, p.RefreshToken)
			if !errors.Is(err, boom) {
				t.Errorf("err = %v, want it to wrap boom", err)
			}
			if errors.Is(err, domain.ErrInvalidRefreshToken) {
				t.Error("an infrastructure failure must not look like an invalid token")
			}
		})
	}
}

func TestRefreshReuseSurfacesRevokeFailure(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)
	if _, err := e.auth.Refresh(ctx, p.RefreshToken); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	e.store.err = nil
	failing := &failingFamilyStore{fakeTokenStore: e.store, err: boom}
	e.auth.store = failing
	if _, err := e.auth.Refresh(ctx, p.RefreshToken); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the revoke failure", err)
	}
}

// failingFamilyStore fails only RevokeFamily.
type failingFamilyStore struct {
	*fakeTokenStore
	err error
}

func (s *failingFamilyStore) RevokeFamily(_ context.Context, _ string, _ time.Time) error {
	return s.err
}

func TestLogout(t *testing.T) {
	e := newAuthEnv(t)
	first := e.login(t)
	second, _ := e.auth.Refresh(ctx, first.RefreshToken)
	other := e.login(t)

	if err := e.auth.Logout(ctx, second.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.Refresh(ctx, second.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("refresh after logout: %v", err)
	}
	if _, err := e.auth.Refresh(ctx, other.RefreshToken); err != nil {
		t.Errorf("logout signed out a different login: %v", err)
	}
}

func TestLogoutIsIdempotent(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)
	for range 2 {
		if err := e.auth.Logout(ctx, p.RefreshToken); err != nil {
			t.Errorf("Logout: %v", err)
		}
	}
	if err := e.auth.Logout(ctx, "unknown"); err != nil {
		t.Errorf("unknown token: %v", err)
	}
	if err := e.auth.Logout(ctx, ""); err != nil {
		t.Errorf("empty token: %v", err)
	}
}

func TestLogoutStoreFailures(t *testing.T) {
	boom := errors.New("boom")
	e := newAuthEnv(t)
	p := e.login(t)

	e.store.err = boom
	if err := e.auth.Logout(ctx, p.RefreshToken); !errors.Is(err, boom) {
		t.Errorf("lookup failure: %v", err)
	}

	e.store.err = nil
	e.auth.store = &failingFamilyStore{fakeTokenStore: e.store, err: boom}
	if err := e.auth.Logout(ctx, p.RefreshToken); !errors.Is(err, boom) {
		t.Errorf("revoke failure: %v", err)
	}
}

func TestVerifyAccessToken(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)
	if id, err := e.auth.VerifyAccessToken(p.AccessToken); err != nil || id != e.user.ID {
		t.Errorf("Verify = %q, %v", id, err)
	}
	if _, err := e.auth.VerifyAccessToken("nope"); !errors.Is(err, domain.ErrInvalidToken) {
		t.Errorf("err = %v", err)
	}
}

func TestSystemClock(t *testing.T) {
	if d := time.Since(SystemClock{}.Now()); d < 0 || d > time.Minute {
		t.Errorf("SystemClock is off by %v", d)
	}
}

// failingRevokeStore fails only Revoke.
type failingRevokeStore struct {
	*fakeTokenStore
	err error
}

func (s *failingRevokeStore) Revoke(context.Context, string, time.Time) (bool, error) {
	return false, s.err
}

func TestRefreshRevokeFailure(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)
	boom := errors.New("boom")
	e.auth.store = &failingRevokeStore{fakeTokenStore: e.store, err: boom}
	if _, err := e.auth.Refresh(ctx, p.RefreshToken); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the revoke failure", err)
	}
}

func TestRefreshRandomFailure(t *testing.T) {
	e := newAuthEnv(t)
	p := e.login(t)
	e.auth.random = strings.NewReader("")
	if _, err := e.auth.Refresh(ctx, p.RefreshToken); err == nil || errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("err = %v, want a generation failure", err)
	}
}
