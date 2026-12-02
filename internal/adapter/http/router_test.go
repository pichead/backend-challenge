package http

import (
	"encoding/json"
	"io"
	nethttp "net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthz(t *testing.T) {
	app := NewApp()

	resp, err := app.Test(httptest.NewRequest(nethttp.MethodGet, "/healthz", nil))
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != nethttp.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, nethttp.StatusOK)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var got map[string]string
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("body is not JSON: %q", body)
	}
	if got["status"] != "ok" {
		t.Fatalf(`status field = %q, want "ok"`, got["status"])
	}
}

func TestUnknownRouteIs404(t *testing.T) {
	app := NewApp()

	resp, err := app.Test(httptest.NewRequest(nethttp.MethodGet, "/nope", nil))
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != nethttp.StatusNotFound {
		t.Fatalf("status = %d, want %d", resp.StatusCode, nethttp.StatusNotFound)
	}
}
