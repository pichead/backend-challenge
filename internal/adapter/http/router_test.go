package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

// get sends a GET request and returns the status code and the decoded JSON body.
func get(t *testing.T, app *fiber.App, path string) (int, map[string]any) {
	t.Helper()

	resp, err := app.Test(httptest.NewRequest(nethttp.MethodGet, path, nil))
	if err != nil {
		t.Fatalf("request %s failed: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	// Only JSON responses are decoded; a plain-text 404 leaves body nil.
	var body map[string]any
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("body of %s is not valid JSON: %q", path, raw)
		}
	}
	return resp.StatusCode, body
}

func TestHealthz(t *testing.T) {
	// Liveness must not depend on any dependency, even a nil one.
	code, body := get(t, NewApp(nil, Deps{}), "/healthz")

	if code != nethttp.StatusOK {
		t.Fatalf("status = %d, want %d", code, nethttp.StatusOK)
	}
	if body["status"] != "ok" {
		t.Fatalf(`status field = %q, want "ok"`, body["status"])
	}
}

func TestReadyz(t *testing.T) {
	tests := []struct {
		name       string
		db         Pinger
		wantCode   int
		wantStatus string
	}{
		{"dependency up", fakePinger{}, nethttp.StatusOK, "ready"},
		{"dependency down", fakePinger{err: errors.New("connection refused")}, nethttp.StatusServiceUnavailable, "unavailable"},
		{"no dependency configured", nil, nethttp.StatusServiceUnavailable, "unavailable"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := get(t, NewApp(tt.db, Deps{}), "/readyz")

			if code != tt.wantCode {
				t.Fatalf("status = %d, want %d", code, tt.wantCode)
			}
			if body["status"] != tt.wantStatus {
				t.Fatalf("status field = %q, want %q", body["status"], tt.wantStatus)
			}
		})
	}
}

func TestReadyzDoesNotLeakErrorDetails(t *testing.T) {
	secret := "mongodb://user:hunter2@internal-host:27017"
	_, body := get(t, NewApp(fakePinger{err: errors.New(secret)}, Deps{}), "/readyz")

	for k, v := range body {
		if v == secret || k == "error" {
			t.Fatalf("response leaks internal error details: %v", body)
		}
	}
}

func TestUnknownRouteIs404(t *testing.T) {
	code, _ := get(t, NewApp(nil, Deps{}), "/nope")

	if code != nethttp.StatusNotFound {
		t.Fatalf("status = %d, want %d", code, nethttp.StatusNotFound)
	}
}
