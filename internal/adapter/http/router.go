// Package http contains the HTTP adapter (Fiber).
package http

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v3"
	fiberrecover "github.com/gofiber/fiber/v3/middleware/recover"
)

const (
	readyTimeout = 2 * time.Second

	// Request bodies here are tiny JSON objects; a small cap and timeouts
	// limit what a slow or oversized client can cost.
	bodyLimit    = 64 * 1024
	readTimeout  = 10 * time.Second
	writeTimeout = 10 * time.Second
	idleTimeout  = 60 * time.Second
)

// Pinger is implemented by dependencies whose reachability /readyz reports.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps are the collaborators of the API routes. When Users or Auth is nil only
// the health routes are registered.
type Deps struct {
	Users  UserService
	Auth   AuthService
	Logger *log.Logger // defaults to the standard logger
}

// NewApp builds the Fiber application with all routes registered.
// db may be nil, in which case /readyz always reports not ready.
func NewApp(db Pinger, d Deps) *fiber.App {
	logger := d.Logger
	if logger == nil {
		logger = log.Default()
	}

	app := fiber.New(fiber.Config{
		ErrorHandler: newErrorHandler(logger),
		BodyLimit:    bodyLimit,
		ReadTimeout:  readTimeout,
		WriteTimeout: writeTimeout,
		IdleTimeout:  idleTimeout,
	})

	// Order matters: the logger is outermost so it also sees panics, which the
	// recover middleware turns into errors for the error handler.
	app.Use(requestLogger(logger))
	app.Use(fiberrecover.New())

	app.Get("/healthz", healthz)
	app.Get("/readyz", readyz(db))

	if d.Users != nil && d.Auth != nil {
		registerAPI(app, handlers{users: d.Users, auth: d.Auth})
	}
	return app
}

func registerAPI(app *fiber.App, h handlers) {
	auth := app.Group("/auth")
	auth.Post("/register", h.register)
	auth.Post("/login", h.login)
	auth.Post("/refresh", h.refresh)
	auth.Post("/logout", h.logout)

	users := app.Group("/users", requireAuth(h.auth))
	users.Post("/", h.register)
	users.Get("/", h.listUsers)
	users.Get("/:id", h.getUser)
	users.Patch("/:id", h.updateUser)
	users.Delete("/:id", h.deleteUser)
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
