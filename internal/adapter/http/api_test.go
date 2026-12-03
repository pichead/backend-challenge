package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/pichead/backend-challenge/internal/domain"
	"github.com/pichead/backend-challenge/internal/service"
)

// fakeUsers records its last input and returns the configured result.
type fakeUsers struct {
	user    domain.User
	list    []domain.User
	err     error
	gotID   string
	gotReg  service.RegisterInput
	gotUpd  service.UpdateInput
	deleted string
}

func (f *fakeUsers) Register(_ context.Context, in service.RegisterInput) (domain.User, error) {
	f.gotReg = in
	return f.user, f.err
}
func (f *fakeUsers) Get(_ context.Context, id string) (domain.User, error) {
	f.gotID = id
	return f.user, f.err
}
func (f *fakeUsers) List(context.Context) ([]domain.User, error) { return f.list, f.err }
func (f *fakeUsers) Update(_ context.Context, id string, in service.UpdateInput) (domain.User, error) {
	f.gotID, f.gotUpd = id, in
	return f.user, f.err
}
func (f *fakeUsers) Delete(_ context.Context, id string) error {
	f.deleted = id
	return f.err
}

type fakeAuth struct {
	pair       service.TokenPair
	err        error
	gotEmail   string
	gotPass    string
	gotRefresh string
	loggedOut  string
}

func (f *fakeAuth) Login(_ context.Context, email, pass string) (service.TokenPair, error) {
	f.gotEmail, f.gotPass = email, pass
	return f.pair, f.err
}
func (f *fakeAuth) Refresh(_ context.Context, tok string) (service.TokenPair, error) {
	f.gotRefresh = tok
	return f.pair, f.err
}
func (f *fakeAuth) Logout(_ context.Context, tok string) error {
	f.loggedOut = tok
	return f.err
}
func (f *fakeAuth) VerifyAccessToken(token string) (string, error) {
	if token != "good-token" {
		return "", domain.ErrInvalidToken
	}
	return "caller-1", nil
}

type env struct {
	app   *fiber.App
	users *fakeUsers
	auth  *fakeAuth
	logs  *bytes.Buffer
}

var ann = domain.User{ID: "u1", Name: "Ann", Email: "ann@example.com", PasswordHash: "SECRET-HASH", CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}

func newEnv() *env {
	e := &env{
		users: &fakeUsers{user: ann},
		auth: &fakeAuth{pair: service.TokenPair{
			AccessToken: "acc", AccessExpiresAt: time.Now().Add(15 * time.Minute),
			RefreshToken: "ref", RefreshExpiresAt: time.Now().Add(7 * 24 * time.Hour),
		}},
		logs: &bytes.Buffer{},
	}
	e.app = NewApp(nil, Deps{Users: e.users, Auth: e.auth, Logger: log.New(e.logs, "", 0)})
	return e
}

// do sends a request. token "" means no Authorization header.
func (e *env) do(t *testing.T, method, path, token, body string) (int, map[string]any, *nethttp.Response) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := e.app.Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s %s: body is not a JSON object: %q", method, path, raw)
		}
	}
	return resp.StatusCode, out, resp
}

func errCode(body map[string]any) string {
	m, _ := body["error"].(map[string]any)
	code, _ := m["code"].(string)
	return code
}

func TestRegister(t *testing.T) {
	e := newEnv()
	code, body, _ := e.do(t, "POST", "/auth/register", "", `{"name":"Ann","email":"ann@example.com","password":"password123"}`)

	if code != 201 {
		t.Fatalf("status = %d, body %v", code, body)
	}
	if body["id"] != "u1" || body["name"] != "Ann" || body["email"] != "ann@example.com" || body["created_at"] != "2026-01-02T03:04:05Z" {
		t.Errorf("body = %v", body)
	}
	if _, leaked := body["password"]; leaked {
		t.Error("response has a password field")
	}
	if _, leaked := body["password_hash"]; leaked {
		t.Error("response has a password_hash field")
	}
	if e.users.gotReg != (service.RegisterInput{Name: "Ann", Email: "ann@example.com", Password: "password123"}) {
		t.Errorf("service got %+v", e.users.gotReg)
	}
}

func TestErrorMapping(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"validation", &domain.ValidationError{Field: "email", Reason: "is required"}, 400, "validation_error"},
		{"email taken", domain.ErrEmailTaken, 409, "email_taken"},
		{"not found", domain.ErrNotFound, 404, "not_found"},
		{"wrapped not found", errors.Join(errors.New("ctx"), domain.ErrNotFound), 404, "not_found"},
		{"internal", errors.New("mongodb://user:hunter2@internal-host failed"), 500, "internal_error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv()
			e.users.err = tc.err
			code, body, _ := e.do(t, "POST", "/auth/register", "", `{"name":"A","email":"a@b.co","password":"password123"}`)
			if code != tc.status || errCode(body) != tc.code {
				t.Errorf("got %d %v, want %d %s", code, body, tc.status, tc.code)
			}
			if raw, _ := json.Marshal(body); strings.Contains(string(raw), "hunter2") {
				t.Errorf("internal detail leaked to the client: %s", raw)
			}
		})
	}
}

func TestValidationErrorNamesTheField(t *testing.T) {
	e := newEnv()
	e.users.err = &domain.ValidationError{Field: "password", Reason: "must be 8-72 bytes"}
	_, body, _ := e.do(t, "POST", "/auth/register", "", `{"name":"A","email":"a@b.co","password":"x"}`)
	detail := body["error"].(map[string]any)
	if detail["field"] != "password" || !strings.Contains(detail["message"].(string), "8-72") {
		t.Errorf("detail = %v", detail)
	}
}

func TestBadRequestBodies(t *testing.T) {
	tests := []struct {
		name, body string
	}{
		{"empty", ""},
		{"not json", "hello"},
		{"array", `[1]`},
		{"unknown field", `{"name":"A","email":"a@b.co","password":"password123","admin":true}`},
		{"wrong type", `{"name":5}`},
		{"trailing data", `{"name":"A"} {"name":"B"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv()
			code, body, _ := e.do(t, "POST", "/auth/register", "", tc.body)
			if code != 400 || errCode(body) != "invalid_json" {
				t.Errorf("got %d %v", code, body)
			}
			if e.users.gotReg != (service.RegisterInput{}) {
				t.Error("service was called with a bad body")
			}
		})
	}
}

func TestBodyTooLarge(t *testing.T) {
	e := newEnv()
	big := `{"name":"` + strings.Repeat("a", bodyLimit) + `"}`
	req := httptest.NewRequest("POST", "/auth/register", strings.NewReader(big))
	resp, err := e.app.Test(req)

	// fasthttp rejects an oversized body while reading the request, before any
	// handler runs. Over a real connection that becomes a 413 response; the
	// in-memory test transport reports it as an error instead.
	if err == nil {
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != 413 {
			t.Errorf("status = %d, want 413", resp.StatusCode)
		}
	} else if !strings.Contains(err.Error(), "body size exceeds") {
		t.Errorf("unexpected error: %v", err)
	}
	if e.users.gotReg != (service.RegisterInput{}) {
		t.Error("service was called with an oversized body")
	}
}

func TestLogin(t *testing.T) {
	e := newEnv()
	code, body, _ := e.do(t, "POST", "/auth/login", "", `{"email":"ann@example.com","password":"password123"}`)
	if code != 200 {
		t.Fatalf("status = %d, body %v", code, body)
	}
	if body["access_token"] != "acc" || body["refresh_token"] != "ref" || body["token_type"] != "Bearer" {
		t.Errorf("body = %v", body)
	}
	if n, _ := body["expires_in"].(float64); n < 890 || n > 900 {
		t.Errorf("expires_in = %v, want about 900", body["expires_in"])
	}
	if e.auth.gotEmail != "ann@example.com" || e.auth.gotPass != "password123" {
		t.Errorf("service got %q %q", e.auth.gotEmail, e.auth.gotPass)
	}

	e.auth.err = domain.ErrInvalidCredentials
	code, body, _ = e.do(t, "POST", "/auth/login", "", `{"email":"ann@example.com","password":"nope"}`)
	if code != 401 || errCode(body) != "invalid_credentials" {
		t.Errorf("bad login: %d %v", code, body)
	}
}

func TestRefreshAndLogout(t *testing.T) {
	e := newEnv()
	code, body, _ := e.do(t, "POST", "/auth/refresh", "", `{"refresh_token":"old"}`)
	if code != 200 || body["refresh_token"] != "ref" || e.auth.gotRefresh != "old" {
		t.Errorf("refresh: %d %v got %q", code, body, e.auth.gotRefresh)
	}

	e.auth.err = domain.ErrInvalidRefreshToken
	code, body, _ = e.do(t, "POST", "/auth/refresh", "", `{"refresh_token":"old"}`)
	if code != 401 || errCode(body) != "invalid_refresh_token" {
		t.Errorf("bad refresh: %d %v", code, body)
	}

	e.auth.err = nil
	code, _, _ = e.do(t, "POST", "/auth/logout", "", `{"refresh_token":"tok"}`)
	if code != 204 || e.auth.loggedOut != "tok" {
		t.Errorf("logout: %d, got %q", code, e.auth.loggedOut)
	}
}

func TestProtectedRoutesNeedAToken(t *testing.T) {
	routes := []struct{ method, path, body string }{
		{"GET", "/users", ""},
		{"POST", "/users", `{"name":"A","email":"a@b.co","password":"password123"}`},
		{"GET", "/users/u1", ""},
		{"PATCH", "/users/u1", `{"name":"B"}`},
		{"DELETE", "/users/u1", ""},
	}
	headers := []struct {
		name, value, code string
	}{
		{"no header", "", "missing_token"},
		{"wrong scheme", "Basic abc", "missing_token"},
		{"empty token", "Bearer ", "missing_token"},
		{"bad token", "Bearer nope", "invalid_token"},
	}
	for _, r := range routes {
		for _, h := range headers {
			t.Run(r.method+" "+r.path+" "+h.name, func(t *testing.T) {
				e := newEnv()
				req := httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
				if h.value != "" {
					req.Header.Set("Authorization", h.value)
				}
				resp, err := e.app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = resp.Body.Close() }()
				var body map[string]any
				_ = json.NewDecoder(resp.Body).Decode(&body)

				if resp.StatusCode != 401 || errCode(body) != h.code {
					t.Errorf("got %d %v", resp.StatusCode, body)
				}
				if resp.Header.Get("WWW-Authenticate") != "Bearer" {
					t.Errorf("WWW-Authenticate = %q", resp.Header.Get("WWW-Authenticate"))
				}
				if e.users.gotID != "" || e.users.deleted != "" || e.users.gotReg != (service.RegisterInput{}) {
					t.Error("handler ran without a valid token")
				}
			})
		}
	}
}

func TestBearerSchemeIsCaseInsensitive(t *testing.T) {
	e := newEnv()
	req := httptest.NewRequest("GET", "/users/u1", nil)
	req.Header.Set("Authorization", "bearer good-token")
	resp, err := e.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Errorf("status = %d", resp.StatusCode)
	}
}

func TestUserEndpoints(t *testing.T) {
	e := newEnv()
	e.users.list = []domain.User{ann, {ID: "u2", Name: "Bob", Email: "bob@example.com", PasswordHash: "SECRET-HASH"}}

	code, body, _ := e.do(t, "GET", "/users", "good-token", "")
	list, _ := body["users"].([]any)
	if code != 200 || len(list) != 2 {
		t.Fatalf("list: %d %v", code, body)
	}
	if raw, _ := json.Marshal(body); strings.Contains(string(raw), "SECRET-HASH") {
		t.Error("password hash leaked in list")
	}

	code, body, _ = e.do(t, "GET", "/users/u1", "good-token", "")
	if code != 200 || body["id"] != "u1" || e.users.gotID != "u1" {
		t.Errorf("get: %d %v", code, body)
	}

	code, _, _ = e.do(t, "POST", "/users", "good-token", `{"name":"Ann","email":"ann@example.com","password":"password123"}`)
	if code != 201 {
		t.Errorf("create: %d", code)
	}

	code, _, _ = e.do(t, "PATCH", "/users/u1", "good-token", `{"name":"Ann B"}`)
	if code != 200 || e.users.gotID != "u1" || e.users.gotUpd.Name == nil || *e.users.gotUpd.Name != "Ann B" || e.users.gotUpd.Email != nil {
		t.Errorf("update: %d %+v", code, e.users.gotUpd)
	}

	code, _, _ = e.do(t, "DELETE", "/users/u1", "good-token", "")
	if code != 204 || e.users.deleted != "u1" {
		t.Errorf("delete: %d deleted=%q", code, e.users.deleted)
	}
}

func TestEmptyListIsAnArray(t *testing.T) {
	e := newEnv()
	e.users.list = nil
	_, body, _ := e.do(t, "GET", "/users", "good-token", "")
	if list, ok := body["users"].([]any); !ok || len(list) != 0 {
		t.Errorf("users = %#v, want []", body["users"])
	}
}

func TestUserEndpointsNotFoundAndConflict(t *testing.T) {
	e := newEnv()
	e.users.err = domain.ErrNotFound
	for _, r := range [][2]string{{"GET", ""}, {"PATCH", `{"name":"B"}`}, {"DELETE", ""}} {
		code, body, _ := e.do(t, r[0], "/users/missing", "good-token", r[1])
		if code != 404 || errCode(body) != "not_found" {
			t.Errorf("%s: %d %v", r[0], code, body)
		}
	}

	e.users.err = domain.ErrEmailTaken
	code, body, _ := e.do(t, "PATCH", "/users/u1", "good-token", `{"email":"taken@example.com"}`)
	if code != 409 || errCode(body) != "email_taken" {
		t.Errorf("conflict: %d %v", code, body)
	}
}

func TestUnknownRouteIsJSON404(t *testing.T) {
	code, body, _ := newEnv().do(t, "GET", "/nope", "", "")
	if code != 404 || errCode(body) != "not_found" {
		t.Errorf("got %d %v", code, body)
	}
}

func TestRequestLogging(t *testing.T) {
	e := newEnv()
	e.do(t, "GET", "/users/missing?token=secret-in-query", "bad", "")
	e.do(t, "GET", "/healthz", "", "")

	out := e.logs.String()
	for _, want := range []string{"method=GET", "path=/users/missing", "status=401", "path=/healthz", "status=200", "duration="} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret-in-query") || strings.Contains(out, "bad") {
		t.Errorf("log leaks query or token:\n%s", out)
	}
}

func TestPanicBecomes500(t *testing.T) {
	e := newEnv()
	e.app.Get("/boom", func(fiber.Ctx) error { panic("secret internal detail") })

	code, body, _ := e.do(t, "GET", "/boom", "", "")
	if code != 500 || errCode(body) != "internal_error" {
		t.Errorf("got %d %v", code, body)
	}
	if raw, _ := json.Marshal(body); strings.Contains(string(raw), "secret internal detail") {
		t.Error("panic message leaked to client")
	}
	if !strings.Contains(e.logs.String(), "status=500") {
		t.Errorf("panic request was not logged:\n%s", e.logs.String())
	}
	// The server keeps working.
	if code, _, _ := e.do(t, "GET", "/healthz", "", ""); code != 200 {
		t.Errorf("server broken after panic: %d", code)
	}
}

func TestAPIRoutesAbsentWithoutDeps(t *testing.T) {
	app := NewApp(nil, Deps{})
	resp, err := app.Test(httptest.NewRequest("POST", "/auth/login", strings.NewReader("{}")))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 404 {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}
