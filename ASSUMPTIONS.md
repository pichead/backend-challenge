# Assumptions and design decisions

The decisions behind the implementation, and what the brief left open.

## Framework

- The brief only asks for a RESTful API in Go, so Fiber is used instead of `net/http`.
- Business logic does not import Fiber or the Mongo driver (ports and adapters), so the framework can be swapped and the logic tested with fakes.

## Authentication

- Access token: JWT signed with HS256 as required by the brief. Short lifetime (15 minutes). The verifier pins the algorithm to HS256 and requires `exp`.
- The signing secret comes from the environment. The service refuses to start if it is missing or shorter than 32 bytes.
- Refresh token (extra, not in the brief): a random opaque string, not a JWT.
  - Only its SHA-256 hash is stored in MongoDB.
  - Every refresh issues a new pair and revokes the old token (rotation).
  - Re-using a revoked refresh token revokes the whole token family (assumed theft).
  - Logout revokes the family. A TTL index removes expired records.
- JWT library: `github.com/golang-jwt/jwt/v5`. Tokens carry only `sub`, `iat` and `exp`. A token without `exp` or `sub`, or signed with any other algorithm (including `none`), is rejected.
- Refresh token lifetime: 7 days. Refresh and logout errors do not say whether a token was unknown, expired or revoked.
- Refresh rotation is made safe against concurrent use: the store revokes a token with one atomic compare-and-set, so if two requests present the same token only one succeeds, and the other counts as re-use and revokes the family.
- A refresh token whose user no longer exists is rejected and its family revoked.
- Logout is idempotent: an unknown or empty token is not an error.
- Collections: `users` (unique index on `email`) and `refresh_tokens` (the token hash is the `_id`; index on `family_id`; TTL index on `expires_at`). MongoDB removes expired records about a minute late, so the service still checks expiry itself.
- A malformed user ID (not a 24-character hex ObjectID) is treated as "not found", not as a server error.
- `Revoke` on the refresh token store is one conditional `UpdateOne` (`revoked_at` must be null), which MongoDB applies atomically; the integration tests run 20 concurrent revokes and refreshes and expect exactly one winner.
- Integration tests are behind the `integration` build tag and use a throw-away database per test: `make test-integration`. Set `MONGO_HOST_PORT` in `.env` if port 27017 is already taken.
- Endpoints: `POST /auth/register`, `/auth/login`, `/auth/refresh`, `/auth/logout` are public. `POST/GET /users` and `GET/PATCH/DELETE /users/:id` need `Authorization: Bearer <access token>`. `POST /users` does the same as `/auth/register` for a logged-in caller, because the brief lists "create a new user" among the user operations.
- The brief has no roles, so any authenticated user can read, update and delete any user.
- Access tokens are stateless: after a user is deleted, an access token already issued stays valid until it expires (at most 15 minutes), though the user's refresh tokens stop working at once.
- Every error response has the shape `{"error": {"code", "message", "field"?}}`. Unexpected errors are logged and shown as a generic 500. Unknown JSON fields and trailing data are rejected with 400.
- Request bodies are limited to 64 KB, and the server sets read, write and idle timeouts. An oversized body is rejected by the HTTP server itself with a plain 413, before any handler runs.
- The request log has method, path, status and duration. The query string and headers are never logged.
- Login failures return one generic error, so a caller cannot tell whether an email exists.
- Passwords are hashed with bcrypt (inputs longer than 72 bytes are rejected, because bcrypt ignores the rest).

## Users

- `email` is unique. Uniqueness is enforced by a MongoDB unique index and by mapping the duplicate-key error, not only by a check in code, to stay correct under concurrent requests.
- Emails are trimmed and lower-cased before validation, storage and lookup, so `Ann@x.com` and `ann@x.com` are the same user.
- Name: 1-100 characters after trimming. Password: 8-72 bytes.
- Password hashes are never returned in any response.
- Update accepts `name` and `email` only, as in the brief.

## gRPC and API docs

- gRPC (bonus) has `CreateUser` and `GetUser`, both needing the same access token as the REST API in the `authorization` metadata. It uses plaintext on port 9090: TLS is assumed to be added by whatever sits in front of it in production. Server reflection is off.
- The Bruno collection is written by hand in Bruno's `.bru` text format and follows the real request flow. It has not been run with the Bruno tool yet, so run it once (`cd bruno && npx @usebruno/cli run --env local`) before relying on it.
- Two access tokens issued in the same second for the same user are identical, because the claims are only `sub`, `iat` and `exp`. This does no harm: they expire together and carry no extra rights.

## Background task

- A goroutine logs the total number of users every 10 seconds. It stops when the application context is cancelled (graceful shutdown).
  - The first line appears after the first 10 seconds, not at start-up.
  - Each count has a 5 second timeout. A failed or timed-out count is logged and the job keeps running.
  - On shutdown the job is stopped and awaited before the database connection is closed.

## Part 2 (Lottery Search)

- A design document only, no code, as the brief requires.
- Assumption: 10 million tickets, each a 6-digit number. Numbers can repeat across tickets, so a ticket is not the same thing as a distinct number.

## Versions

- Built and tested with Go 1.26, Fiber v3.7, MongoDB Go driver v2.10, golang-jwt v5.4, gRPC v1.85 and MongoDB 7 (from docker compose).
- `go vet`, `golangci-lint` v2 (default linters), the unit tests with `-race` and the integration tests all pass.
