// Package http contains the HTTP adapter (Fiber).
package http

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v3"
)

const readyTimeout = 2 * time.Second

// Pinger is implemented by dependencies whose reachability /readyz reports.
type Pinger interface {
	Ping(ctx context.Context) error
}

// NewApp builds the Fiber application with all routes registered.
// db may be nil, in which case /readyz always reports not ready.
func NewApp(db Pinger) *fiber.App {
	app := fiber.New()

	app.Get("/healthz", healthz)
	app.Get("/readyz", readyz(db))

	return app
}

// healthz is the liveness probe: the process is up. It checks no dependencies.
func healthz(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"status": "ok"})
}

// readyz is the readiness probe: the service can reach its dependencies.
// Failure details are logged, not returned, so clients learn nothing about internals.
func readyz(db Pinger) fiber.Handler {
	return func(c fiber.Ctx) error {
		if db == nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "unavailable"})
		}

		ctx, cancel := context.WithTimeout(context.Background(), readyTimeout)
		defer cancel()

		if err := db.Ping(ctx); err != nil {
			log.Printf("readyz: dependency check failed: %v", err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "unavailable"})
		}
		return c.JSON(fiber.Map{"status": "ready"})
	}
}
