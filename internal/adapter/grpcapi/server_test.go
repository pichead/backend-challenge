package grpcapi

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/pichead/backend-challenge/internal/adapter/grpcapi/userpb"
	"github.com/pichead/backend-challenge/internal/domain"
	"github.com/pichead/backend-challenge/internal/service"
)

type fakeUsers struct {
	user   domain.User
	err    error
	panics bool
	gotReg service.RegisterInput
	gotID  string
}

func (f *fakeUsers) Register(_ context.Context, in service.RegisterInput) (domain.User, error) {
	if f.panics {
		panic("secret internal detail")
	}
	f.gotReg = in
	return f.user, f.err
}

func (f *fakeUsers) Get(_ context.Context, id string) (domain.User, error) {
	f.gotID = id
	return f.user, f.err
}

type fakeTokens struct{}

func (fakeTokens) VerifyAccessToken(token string) (string, error) {
	if token != "good-token" {
		return "", domain.ErrInvalidToken
	}
	return "caller", nil
}

var ann = domain.User{ID: "u1", Name: "Ann", Email: "ann@example.com", PasswordHash: "SECRET-HASH", CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}

// setup starts the server on an in-memory listener and returns a client.
func setup(t *testing.T, users *fakeUsers) (userpb.UserServiceClient, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	lis := bufconn.Listen(1 << 20)
	srv := NewServer(users, fakeTokens{}, log.New(logs, "", 0))
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return userpb.NewUserServiceClient(conn), logs
}

func withToken(token string) context.Context {
	return metadata.AppendToOutgoingContext(context.Background(), "authorization", token)
}

func TestGetUser(t *testing.T) {
	users := &fakeUsers{user: ann}
	client, _ := setup(t, users)

	got, err := client.GetUser(withToken("Bearer good-token"), &userpb.GetUserRequest{Id: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetId() != "u1" || got.GetName() != "Ann" || got.GetEmail() != "ann@example.com" || !got.GetCreatedAt().AsTime().Equal(ann.CreatedAt) {
		t.Errorf("got %v", got)
	}
	if users.gotID != "u1" {
		t.Errorf("service got id %q", users.gotID)
	}
	if strings.Contains(got.String(), "SECRET-HASH") {
		t.Error("password hash leaked")
	}
}

func TestCreateUser(t *testing.T) {
	users := &fakeUsers{user: ann}
	client, _ := setup(t, users)

	got, err := client.CreateUser(withToken("bearer good-token"), &userpb.CreateUserRequest{Name: "Ann", Email: "ann@example.com", Password: "password123"})
	if err != nil || got.GetId() != "u1" {
		t.Fatalf("got %v, %v", got, err)
	}
	if users.gotReg != (service.RegisterInput{Name: "Ann", Email: "ann@example.com", Password: "password123"}) {
		t.Errorf("service got %+v", users.gotReg)
	}
}

func TestErrorCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want codes.Code
	}{
		{"validation", &domain.ValidationError{Field: "email", Reason: "is required"}, codes.InvalidArgument},
		{"email taken", domain.ErrEmailTaken, codes.AlreadyExists},
		{"not found", domain.ErrNotFound, codes.NotFound},
		{"internal", errors.New("mongodb://user:hunter2@internal-host failed"), codes.Internal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := setup(t, &fakeUsers{err: tc.err})
			_, err := client.GetUser(withToken("Bearer good-token"), &userpb.GetUserRequest{Id: "x"})
			if status.Code(err) != tc.want {
				t.Errorf("code = %v, want %v (%v)", status.Code(err), tc.want, err)
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("internal detail leaked: %v", err)
			}
		})
	}
}

func TestValidationMessageReachesClient(t *testing.T) {
	client, _ := setup(t, &fakeUsers{err: &domain.ValidationError{Field: "password", Reason: "must be 8-72 bytes"}})
	_, err := client.CreateUser(withToken("Bearer good-token"), &userpb.CreateUserRequest{})
	if !strings.Contains(status.Convert(err).Message(), "password") {
		t.Errorf("message = %q", status.Convert(err).Message())
	}
}

func TestAuthRequired(t *testing.T) {
	tests := []struct {
		name  string
		ctx   context.Context
		wants string
	}{
		{"no metadata", context.Background(), "missing"},
		{"wrong scheme", withToken("Basic abc"), "Bearer"},
		{"empty token", withToken("Bearer "), "Bearer"},
		{"bad token", withToken("Bearer nope"), "invalid or expired"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			users := &fakeUsers{user: ann}
			client, _ := setup(t, users)

			_, err := client.GetUser(tc.ctx, &userpb.GetUserRequest{Id: "u1"})
			if status.Code(err) != codes.Unauthenticated || !strings.Contains(status.Convert(err).Message(), tc.wants) {
				t.Errorf("got %v", err)
			}
			_, err = client.CreateUser(tc.ctx, &userpb.CreateUserRequest{Name: "A"})
			if status.Code(err) != codes.Unauthenticated {
				t.Errorf("CreateUser got %v", err)
			}
			if users.gotID != "" || users.gotReg != (service.RegisterInput{}) {
				t.Error("handler ran without a valid token")
			}
		})
	}
}

func TestPanicBecomesInternal(t *testing.T) {
	client, logs := setup(t, &fakeUsers{panics: true})

	_, err := client.CreateUser(withToken("Bearer good-token"), &userpb.CreateUserRequest{})
	if status.Code(err) != codes.Internal || strings.Contains(err.Error(), "secret internal detail") {
		t.Errorf("got %v", err)
	}
	if !strings.Contains(logs.String(), "panic in") {
		t.Errorf("panic was not logged:\n%s", logs.String())
	}
	// The server survived.
	if _, err := client.GetUser(withToken("Bearer good-token"), &userpb.GetUserRequest{Id: "u1"}); err != nil {
		t.Errorf("server broken after panic: %v", err)
	}
}

func TestRequestLogging(t *testing.T) {
	client, logs := setup(t, &fakeUsers{user: ann})
	_, _ = client.GetUser(withToken("Bearer good-token"), &userpb.GetUserRequest{Id: "u1"})
	_, _ = client.GetUser(context.Background(), &userpb.GetUserRequest{Id: "u1"})

	out := logs.String()
	for _, want := range []string{"method=/user.v1.UserService/GetUser", "code=OK", "code=Unauthenticated", "duration="} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "good-token") {
		t.Errorf("log leaks the token:\n%s", out)
	}
}
