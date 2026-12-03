package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pichead/backend-challenge/internal/domain"
)

var ctx = context.Background()

func ptr(s string) *string { return &s }

func newSvc() (*UserService, *fakeRepo) {
	repo := newFakeRepo()
	return NewUserService(repo, fakeHasher{}), repo
}

func register(t *testing.T, s *UserService, name, email string) domain.User {
	t.Helper()
	u, err := s.Register(ctx, RegisterInput{Name: name, Email: email, Password: "password123"})
	if err != nil {
		t.Fatalf("Register(%q): %v", email, err)
	}
	return u
}

func TestRegister(t *testing.T) {
	s, repo := newSvc()

	u, err := s.Register(ctx, RegisterInput{Name: "  Ann  ", Email: "  Ann@Example.COM ", Password: "password123"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if u.ID == "" || u.Name != "Ann" || u.Email != "ann@example.com" {
		t.Fatalf("user not normalised: %+v", u)
	}
	if u.PasswordHash == "password123" || u.PasswordHash == "" {
		t.Fatalf("password was not hashed: %q", u.PasswordHash)
	}
	if got := repo.users[u.ID]; got.PasswordHash != u.PasswordHash {
		t.Fatal("stored hash differs from returned hash")
	}
}

func TestRegisterValidation(t *testing.T) {
	tests := []struct {
		name  string
		in    RegisterInput
		field string
	}{
		{"empty name", RegisterInput{"", "a@b.co", "password123"}, "name"},
		{"blank name", RegisterInput{"   ", "a@b.co", "password123"}, "name"},
		{"long name", RegisterInput{strings.Repeat("x", 101), "a@b.co", "password123"}, "name"},
		{"empty email", RegisterInput{"A", "", "password123"}, "email"},
		{"bad email", RegisterInput{"A", "not-an-email", "password123"}, "email"},
		{"display-name email", RegisterInput{"A", "Bob <bob@x.com>", "password123"}, "email"},
		{"short password", RegisterInput{"A", "a@b.co", "short"}, "password"},
		{"password over 72 bytes", RegisterInput{"A", "a@b.co", strings.Repeat("p", 73)}, "password"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, repo := newSvc()
			_, err := s.Register(ctx, tt.in)

			var ve *domain.ValidationError
			if !errors.As(err, &ve) || ve.Field != tt.field {
				t.Fatalf("err = %v, want ValidationError on %q", err, tt.field)
			}
			if len(repo.users) != 0 {
				t.Fatal("invalid input must not reach the repository")
			}
		})
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	s, _ := newSvc()
	register(t, s, "Ann", "ann@example.com")

	// Same address, different case: normalisation must make it a duplicate.
	_, err := s.Register(ctx, RegisterInput{Name: "Other", Email: "ANN@example.com", Password: "password123"})
	if !errors.Is(err, domain.ErrEmailTaken) {
		t.Fatalf("err = %v, want ErrEmailTaken", err)
	}
}

func TestRegisterDependencyFailures(t *testing.T) {
	boom := errors.New("boom")

	t.Run("hasher fails", func(t *testing.T) {
		s := NewUserService(newFakeRepo(), fakeHasher{hashErr: boom})
		_, err := s.Register(ctx, RegisterInput{Name: "A", Email: "a@b.co", Password: "password123"})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want wrapped boom", err)
		}
	})
	t.Run("repo fails", func(t *testing.T) {
		repo := newFakeRepo()
		repo.err = boom
		s := NewUserService(repo, fakeHasher{})
		_, err := s.Register(ctx, RegisterInput{Name: "A", Email: "a@b.co", Password: "password123"})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want wrapped boom", err)
		}
	})
}

func TestGet(t *testing.T) {
	s, _ := newSvc()
	u := register(t, s, "Ann", "ann@example.com")

	got, err := s.Get(ctx, u.ID)
	if err != nil || got.ID != u.ID {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := s.Get(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestList(t *testing.T) {
	s, repo := newSvc()

	if got, err := s.List(ctx); err != nil || len(got) != 0 {
		t.Fatalf("empty List = %v, %v", got, err)
	}
	register(t, s, "Ann", "ann@example.com")
	register(t, s, "Bob", "bob@example.com")
	got, err := s.List(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("List = %v, %v; want 2 users", got, err)
	}

	repo.err = errors.New("db down")
	if _, err := s.List(ctx); err == nil {
		t.Fatal("repo error must be returned")
	}
}

func TestUpdate(t *testing.T) {
	s, _ := newSvc()
	a := register(t, s, "Ann", "ann@example.com")
	register(t, s, "Bob", "bob@example.com")

	t.Run("name only", func(t *testing.T) {
		u, err := s.Update(ctx, a.ID, UpdateInput{Name: ptr(" Ann B. ")})
		if err != nil || u.Name != "Ann B." || u.Email != "ann@example.com" {
			t.Fatalf("Update = %+v, %v", u, err)
		}
	})
	t.Run("email normalised", func(t *testing.T) {
		u, err := s.Update(ctx, a.ID, UpdateInput{Email: ptr("NEW@Example.com")})
		if err != nil || u.Email != "new@example.com" {
			t.Fatalf("Update = %+v, %v", u, err)
		}
	})
	t.Run("keeping own email is fine", func(t *testing.T) {
		if _, err := s.Update(ctx, a.ID, UpdateInput{Email: ptr("new@example.com")}); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("email owned by another user", func(t *testing.T) {
		_, err := s.Update(ctx, a.ID, UpdateInput{Email: ptr("bob@example.com")})
		if !errors.Is(err, domain.ErrEmailTaken) {
			t.Fatalf("err = %v, want ErrEmailTaken", err)
		}
	})
	t.Run("nothing to update", func(t *testing.T) {
		_, err := s.Update(ctx, a.ID, UpdateInput{})
		var ve *domain.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
	})
	t.Run("invalid values", func(t *testing.T) {
		for _, in := range []UpdateInput{{Name: ptr(" ")}, {Email: ptr("nope")}} {
			var ve *domain.ValidationError
			if _, err := s.Update(ctx, a.ID, in); !errors.As(err, &ve) {
				t.Fatalf("err = %v, want ValidationError", err)
			}
		}
	})
	t.Run("unknown user", func(t *testing.T) {
		if _, err := s.Update(ctx, "missing", UpdateInput{Name: ptr("X")}); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
}

func TestUpdateDoesNotChangePassword(t *testing.T) {
	s, _ := newSvc()
	a := register(t, s, "Ann", "ann@example.com")
	if _, err := s.Update(ctx, a.ID, UpdateInput{Name: ptr("Ann B.")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "ann@example.com", "password123"); err != nil {
		t.Fatalf("login after update: %v", err)
	}
}

func TestDelete(t *testing.T) {
	s, _ := newSvc()
	u := register(t, s, "Ann", "ann@example.com")

	if err := s.Delete(ctx, u.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(ctx, u.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("user still present: %v", err)
	}
	if err := s.Delete(ctx, u.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second Delete err = %v, want ErrNotFound", err)
	}
}

func TestAuthenticate(t *testing.T) {
	s, repo := newSvc()
	u := register(t, s, "Ann", "ann@example.com")

	tests := []struct {
		name, email, password string
		wantErr               error
	}{
		{"valid", "ann@example.com", "password123", nil},
		{"email case and spaces ignored", "  ANN@example.com ", "password123", nil},
		{"wrong password", "ann@example.com", "wrong-password", domain.ErrInvalidCredentials},
		{"unknown email", "ghost@example.com", "password123", domain.ErrInvalidCredentials},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Authenticate(ctx, tt.email, tt.password)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && got.ID != u.ID {
				t.Fatalf("got user %q, want %q", got.ID, u.ID)
			}
		})
	}

	t.Run("repository error is not disguised as bad credentials", func(t *testing.T) {
		repo.err = errors.New("db down")
		_, err := s.Authenticate(ctx, "ann@example.com", "password123")
		if err == nil || errors.Is(err, domain.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want an infrastructure error", err)
		}
	})
}
