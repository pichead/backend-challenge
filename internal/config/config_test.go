package config

import (
	"strings"
	"testing"
)

const goodSecret = "0123456789abcdef0123456789abcdef" // 32 bytes

func lookup(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr string // substring; empty means no error
	}{
		{
			name: "defaults",
			env:  map[string]string{"JWT_SECRET": goodSecret},
			want: Config{Port: "8080", GRPCPort: "9090", MongoURI: "mongodb://localhost:27017", MongoDB: "backend_challenge", JWTSecret: goodSecret},
		},
		{
			name: "all values set",
			env: map[string]string{
				"PORT": "9000", "GRPC_PORT": "9001", "MONGO_URI": "mongodb://mongo:27017", "MONGO_DB": "x", "JWT_SECRET": goodSecret,
			},
			want: Config{Port: "9000", GRPCPort: "9001", MongoURI: "mongodb://mongo:27017", MongoDB: "x", JWTSecret: goodSecret},
		},
		{
			name:    "missing secret",
			env:     map[string]string{},
			wantErr: "JWT_SECRET",
		},
		{
			name:    "short secret",
			env:     map[string]string{"JWT_SECRET": "short"},
			wantErr: "JWT_SECRET",
		},
		{
			name:    "port not a number",
			env:     map[string]string{"JWT_SECRET": goodSecret, "PORT": "abc"},
			wantErr: "PORT",
		},
		{
			name:    "port out of range",
			env:     map[string]string{"JWT_SECRET": goodSecret, "PORT": "70000"},
			wantErr: "PORT",
		},
		{
			name:    "grpc port not a number",
			env:     map[string]string{"JWT_SECRET": goodSecret, "GRPC_PORT": "abc"},
			wantErr: "GRPC_PORT",
		},
		{
			name:    "ports must differ",
			env:     map[string]string{"JWT_SECRET": goodSecret, "PORT": "9000", "GRPC_PORT": "9000"},
			wantErr: "must differ",
		},
		{
			name:    "reports every problem",
			env:     map[string]string{"PORT": "0"},
			wantErr: "PORT",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(lookup(tt.env))

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadReportsAllErrors(t *testing.T) {
	_, err := Load(lookup(map[string]string{"PORT": "0"}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"PORT", "JWT_SECRET"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %s", err, want)
		}
	}
}
