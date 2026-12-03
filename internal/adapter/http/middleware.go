package http

import (
	"log"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

type userIDKey struct{}

// requestLogger logs method, path, status and duration of every request.
// The query string is left out on purpose, so tokens or emails in it are never logged.
//
// It runs the error handler itself (as Fiber's own logger does), because the
// final status code is only known after that handler has written the response.
func requestLogger(logger *log.Logger) fiber.Handler {
	return func(c fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		if err != nil {
			if handlerErr := c.App().Config().ErrorHandler(c, err); handlerErr != nil {
				_ = c.SendStatus(fiber.StatusInternalServerError)
			}
		}
		logger.Printf("method=%s path=%s status=%d duration=%s",
			c.Method(), c.Path(), c.Response().StatusCode(), time.Since(start).Round(time.Microsecond))
		return nil
	}
}

// requireAuth accepts only a valid "Authorization: Bearer <access token>" and
// stores the user ID for the handlers behind it.
func requireAuth(auth AuthService) fiber.Handler {
	return func(c fiber.Ctx) error {
		scheme, token, found := strings.Cut(c.Get(fiber.HeaderAuthorization), " ")
		token = strings.TrimSpace(token)
		if !found || !strings.EqualFold(scheme, "Bearer") || token == "" {
			return errMissingToken
		}
		userID, err := auth.VerifyAccessToken(token)
		if err != nil {
			return errBadToken
		}
		c.Locals(userIDKey{}, userID)
		return c.Next()
	}
}
