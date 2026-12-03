package http

import (
	"errors"
	"log"
	nethttp "net/http"

	"github.com/gofiber/fiber/v3"

	"github.com/pichead/backend-challenge/internal/domain"
)

// apiError is an error that already knows how it is shown to the client.
type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.message }

var (
	errMissingToken = &apiError{nethttp.StatusUnauthorized, "missing_token", "send the access token as: Authorization: Bearer <token>"}
	errBadToken     = &apiError{nethttp.StatusUnauthorized, "invalid_token", "access token is invalid or expired"}
)

func badJSON(msg string) *apiError {
	return &apiError{nethttp.StatusBadRequest, "invalid_json", msg}
}

// errorBody is the single shape of every error response.
type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

// newErrorHandler maps domain and framework errors to HTTP responses.
// Unexpected errors are logged and shown as a generic 500, so internal details
// (driver messages, hosts, panics) never reach the client.
func newErrorHandler(logger *log.Logger) fiber.ErrorHandler {
	return func(c fiber.Ctx, err error) error {
		status, detail := classify(err)
		if status == nethttp.StatusInternalServerError {
			logger.Printf("internal error: %v", err)
		}
		if status == nethttp.StatusUnauthorized && (detail.Code == errMissingToken.code || detail.Code == errBadToken.code) {
			c.Set(fiber.HeaderWWWAuthenticate, "Bearer")
		}
		return c.Status(status).JSON(errorBody{Error: detail})
	}
}

func classify(err error) (int, errorDetail) {
	var (
		api *apiError
		val *domain.ValidationError
		fe  *fiber.Error
	)
	switch {
	case errors.As(err, &api):
		return api.status, errorDetail{Code: api.code, Message: api.message}
	case errors.As(err, &val):
		return nethttp.StatusBadRequest, errorDetail{Code: "validation_error", Message: val.Error(), Field: val.Field}
	case errors.Is(err, domain.ErrEmailTaken):
		return nethttp.StatusConflict, errorDetail{Code: "email_taken", Message: domain.ErrEmailTaken.Error()}
	case errors.Is(err, domain.ErrNotFound):
		return nethttp.StatusNotFound, errorDetail{Code: "not_found", Message: "resource not found"}
	case errors.Is(err, domain.ErrInvalidCredentials):
		return nethttp.StatusUnauthorized, errorDetail{Code: "invalid_credentials", Message: domain.ErrInvalidCredentials.Error()}
	case errors.Is(err, domain.ErrInvalidRefreshToken):
		return nethttp.StatusUnauthorized, errorDetail{Code: "invalid_refresh_token", Message: domain.ErrInvalidRefreshToken.Error()}
	case errors.Is(err, domain.ErrInvalidToken):
		return nethttp.StatusUnauthorized, errorDetail{Code: errBadToken.code, Message: errBadToken.message}
	case errors.As(err, &fe):
		return fe.Code, errorDetail{Code: fiberCode(fe.Code), Message: fe.Message}
	}
	return nethttp.StatusInternalServerError, errorDetail{Code: "internal_error", Message: "internal server error"}
}

func fiberCode(status int) string {
	switch status {
	case nethttp.StatusNotFound:
		return "not_found"
	case nethttp.StatusMethodNotAllowed:
		return "method_not_allowed"
	case nethttp.StatusRequestEntityTooLarge:
		return "body_too_large"
	}
	return "http_error"
}
