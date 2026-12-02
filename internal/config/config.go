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
	MongoURI  string
	MongoDB   string
	JWTSecret string
}

// Load builds a Config from the given lookup function (os.Getenv in production).
// Taking the function as a parameter keeps tests free of real environment state.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		Port:      valueOr(getenv("PORT"), "8080"),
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

	if n, err := strconv.Atoi(c.Port); err != nil || n < 1 || n > 65535 {
		errs = append(errs, fmt.Errorf("PORT must be a number between 1 and 65535, got %q", c.Port))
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
