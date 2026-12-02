// Package http contains the HTTP adapter (Fiber).
package http

import "github.com/gofiber/fiber/v3"

// NewApp builds the Fiber application with all routes registered.
func NewApp() *fiber.App {
	app := fiber.New()

	app.Get("/healthz", healthz)

	return app
}

// healthz reports that the process is up. It does not check dependencies.
func healthz(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"status": "ok"})
}
