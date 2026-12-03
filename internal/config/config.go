// Package config is the only place that reads environment variables.
package config

import (
	"errors"
	"fmt"
	"strconv"
)

const minJWTSecretLen = 32

// Config holds all runtime settings.
type Config struct {
	Port      string
	GRPCPort  string
	MongoURI  string
	MongoDB   string
	JWTSecret string
}

// Load builds a Config from the given lookup function (os.Getenv in production).
// Taking the function as a parameter keeps tests free of real environment state.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Port:      valueOr(getenv("PORT"), "8080"),
		GRPCPort:  valueOr(getenv("GRPC_PORT"), "9090"),
		MongoURI:  valueOr(getenv("MONGO_URI"), "mongodb://localhost:27017"),
		MongoDB:   valueOr(getenv("MONGO_DB"), "backend_challenge"),
		JWTSecret: getenv("JWT_SECRET"),
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	var errs []error

	for name, value := range map[string]string{"PORT": c.Port, "GRPC_PORT": c.GRPCPort} {
		if n, err := strconv.Atoi(value); err != nil || n < 1 || n > 65535 {
			errs = append(errs, fmt.Errorf("%s must be a number between 1 and 65535, got %q", name, value))
		}
	}
	if c.Port == c.GRPCPort {
		errs = append(errs, errors.New("PORT and GRPC_PORT must differ"))
	}
	if len(c.JWTSecret) < minJWTSecretLen {
		errs = append(errs, fmt.Errorf("JWT_SECRET must be at least %d bytes", minJWTSecretLen))
	}
	return errors.Join(errs...)
}

func valueOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
