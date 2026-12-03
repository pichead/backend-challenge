# Backend Challenge: User Management API

Solution to the 7-solutions backend coding test (the original brief is in [CHALLENGE.md](CHALLENGE.md)).

- **Part 1**: a REST API (plus a small gRPC API) for user management, written in Go.
- **Part 2**: a design proposal for the lottery search system, in [LOTTERY_DESIGN.md](LOTTERY_DESIGN.md) (no code, as the brief asks).

## Stack

- Go and Fiber v3 (REST), gRPC (bonus)
- MongoDB with the official driver (v2)
- JWT (HS256) access tokens and rotating refresh tokens
- bcrypt for passwords
- Docker and docker compose, Makefile, Bruno collection for sample requests

## Quick start

You need Docker with Compose and `make`.

```bash
cp .env.example .env
```

Edit `.env`: set `MONGO_PASSWORD` and set `JWT_SECRET` to at least 32 bytes. One way to make a secret:

```bash
openssl rand -hex 32
```

Start the API and MongoDB:

```bash
make up
```

Check that it is running:

```bash
curl localhost:8080/healthz
curl localhost:8080/readyz
```

`/healthz` says the process is up. `/readyz` also checks that MongoDB is reachable.

Other commands (`make help` lists them all):

| Command | What it does |
| --- | --- |
| `make up` / `make down` | Start or stop the API and MongoDB (data is kept in a Docker volume) |
| `make logs` | Follow the API logs |
| `make test` | Unit tests |
| `make test-integration` | Integration tests against a real MongoDB |
| `make check` | Format, vet and unit tests |
| `make run` | Run the API on your machine (needs `JWT_SECRET`, and `MONGO_URI` if MongoDB is not at `localhost:27017` without a password, e.g. `mongodb://app:<password>@127.0.0.1:27017/?authSource=admin` for the compose database) |
| `make proto` | Regenerate the gRPC code |

> **Port 27017 already in use?** If MongoDB is installed on your machine, set `MONGO_HOST_PORT=27018` (or any free port) in `.env`. The same works for `API_PORT` and `GRPC_HOST_PORT`.

## Configuration

All settings are environment variables. The API refuses to start if `JWT_SECRET` is missing or shorter than 32 bytes.

| Variable | Default | Meaning |
| --- | --- | --- |
| `JWT_SECRET` | none, required | HS256 signing key, at least 32 bytes |
| `PORT` | `8080` | REST port inside the container or process |
| `GRPC_PORT` | `9090` | gRPC port (must differ from `PORT`) |
| `MONGO_URI` | `mongodb://localhost:27017` | MongoDB connection string (set by compose) |
| `MONGO_DB` | `backend_challenge` | Database name |

These only matter for docker compose, and are set in `.env`: `MONGO_USER`, `MONGO_PASSWORD`, `API_PORT` (host port for REST, default 8080), `GRPC_HOST_PORT` (default 9090), `MONGO_HOST_PORT` (default 27017, bound to `127.0.0.1` only).

Fixed in code: access token lifetime 15 minutes, refresh token lifetime 7 days, request body limit 64 KB, user count log every 10 seconds.

## API

Every error has the same shape: `{"error": {"code": "...", "message": "...", "field": "..."}}` (`field` appears only for validation errors).

| Method | Path | Needs token | Success | Errors |
| --- | --- | --- | --- | --- |
| POST | `/auth/register` | no | 201 user | 400, 409 |
| POST | `/auth/login` | no | 200 tokens | 400, 401 |
| POST | `/auth/refresh` | no | 200 tokens | 400, 401 |
| POST | `/auth/logout` | no | 204 | 400 |
| POST | `/users` | yes | 201 user | 400, 401, 409 |
| GET | `/users` | yes | 200 `{"users": [...]}` | 401 |
| GET | `/users/:id` | yes | 200 user | 401, 404 |
| PATCH | `/users/:id` | yes | 200 user | 400, 401, 404, 409 |
| DELETE | `/users/:id` | yes | 204 | 401, 404 |
| GET | `/healthz`, `/readyz` | no | 200 | `/readyz`: 503 |

Input rules: `name` 1 to 100 characters; `email` a valid address (stored in lower case); `password` 8 to 72 bytes. `PATCH` accepts `name`, `email` or both. Unknown JSON fields are rejected. Passwords and hashes are never returned.

The examples below were copied from a real run (tokens shortened where marked `...`).

### Register

```bash
curl -s -X POST localhost:8080/auth/register -H 'Content-Type: application/json' \
  -d '{"name":"Ann","email":"ann@example.com","password":"password123"}'
```

```json
{"id":"6b11498c3d529cb0fe4114ed","name":"Ann","email":"ann@example.com","created_at":"2026-12-03T10:50:52.17Z"}
```

Registering the same email again returns `409`:

```json
{"error":{"code":"email_taken","message":"email already registered"}}
```

Invalid input returns `400`:

```json
{"error":{"code":"validation_error","message":"invalid name: is required","field":"name"}}
```

### Login

```bash
curl -s -X POST localhost:8080/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"ann@example.com","password":"password123"}'
```

```json
{"access_token":"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOi...","token_type":"Bearer","expires_in":900,"refresh_token":"l4NpYbowKBqvjzYYgA9FY5T1-VlrMjrcC83QVROgW5g","refresh_expires_in":604800}
```

A wrong password and an unknown email both return the same `401`, so nobody can use login to find out which emails exist:

```json
{"error":{"code":"invalid_credentials","message":"invalid email or password"}}
```

### Calling protected endpoints

Send the access token in the `Authorization` header:

```bash
curl -s localhost:8080/users/6b11498c3d529cb0fe4114ed -H "Authorization: Bearer $ACCESS_TOKEN"
```

```json
{"id":"6b11498c3d529cb0fe4114ed","name":"Ann","email":"ann@example.com","created_at":"2026-12-03T10:50:52.17Z"}
```

Update only the name:

```bash
curl -s -X PATCH localhost:8080/users/6b11498c3d529cb0fe4114ed \
  -H "Authorization: Bearer $ACCESS_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Ann Updated"}'
```

```json
{"id":"6b11498c3d529cb0fe4114ed","name":"Ann Updated","email":"ann@example.com","created_at":"2026-12-03T10:50:52.17Z"}
```

Without a token, or with a bad one, the answer is `401` with a `WWW-Authenticate: Bearer` header:

```json
{"error":{"code":"missing_token","message":"send the access token as: Authorization: Bearer <token>"}}
{"error":{"code":"invalid_token","message":"access token is invalid or expired"}}
```

## Authentication guide (JWT and refresh tokens)

### The two tokens

| | Access token | Refresh token |
| --- | --- | --- |
| Form | JWT, signed with HS256 | 32 random bytes, base64url (not a JWT) |
| Lifetime | 15 minutes | 7 days |
| Sent to | every protected endpoint, in the `Authorization` header | only `/auth/refresh` and `/auth/logout`, in the JSON body |
| Stored by the server | no (it is verified by its signature) | yes, only a SHA-256 hash of it, in MongoDB |

The access token is short-lived so that a leaked one is useful only briefly. The refresh token lets a client stay signed in without asking for the password again.

### How a token is generated

1. `POST /auth/login` checks the email and the bcrypt hash of the password.
2. The server builds the JWT with three claims: `sub` (the user ID), `iat` (issued at) and `exp` (expires at), and signs it with HMAC-SHA256 using `JWT_SECRET`.
3. It also creates a random refresh token, stores its SHA-256 hash with a family ID, and returns both tokens.

A decoded access token from a real run:

```json
{"alg": "HS256", "typ": "JWT"}
{"sub": "6b11498c3d529cb0fe4114ed", "exp": 1796295952, "iat": 1796295052}
```

You can decode one yourself (the middle part is base64url of the payload):

```bash
echo "$ACCESS_TOKEN" | python3 -c 'import sys,json,base64; p=sys.stdin.read().split(".")[1]; print(json.loads(base64.urlsafe_b64decode(p+"="*(-len(p)%4))))'
```

The signature (third part) can only be made by someone who knows `JWT_SECRET`. The server checks it on every request and also checks that the algorithm is exactly HS256, that `exp` is present and in the future, and that `sub` is not empty. Tokens using `alg: none`, another algorithm, a wrong secret or a changed payload are rejected.

### Using the tokens

1. **Log in**, keep both tokens.
2. **Call the API** with `Authorization: Bearer <access_token>`.
3. When the access token expires (a `401` with code `invalid_token`), **refresh**:

   ```bash
   curl -s -X POST localhost:8080/auth/refresh -H 'Content-Type: application/json' \
     -d '{"refresh_token":"l4NpYbowKBqvjzYYgA9FY5T1-VlrMjrcC83QVROgW5g"}'
   ```

   You get a new access token and a **new refresh token**. The old refresh token stops working at once (this is called rotation), so always save the new one.
4. **Log out** with `POST /auth/logout` and the refresh token. This ends that whole login (all tokens that came from it) and answers `204` even for an unknown token.

### Refresh token re-use

If a refresh token that was already used is sent again, the server assumes it may have been stolen. It then revokes **every** token that came from the same login, so the thief and the real owner must both log in again. Real run:

```text
POST /auth/refresh  {old token}      -> 200  (new pair)
POST /auth/refresh  {old token again} -> 401  {"error":{"code":"invalid_refresh_token", ...}}
POST /auth/refresh  {the new token}   -> 401  (the whole login was revoked)
```

If two requests use the same refresh token at the same moment, exactly one succeeds (MongoDB makes the revoke step atomic). Other logins of the same user are not affected.

## gRPC (bonus)

Defined in [api/proto/user/v1/user.proto](api/proto/user/v1/user.proto): `CreateUser` and `GetUser`. The server listens on port 9090 and needs the same access token as the REST API, in the `authorization` metadata. Error codes: `UNAUTHENTICATED`, `INVALID_ARGUMENT`, `ALREADY_EXISTS`, `NOT_FOUND`.

With [grpcurl](https://github.com/fullstorydev/grpcurl) (no server reflection is enabled, so pass the `.proto`):

```bash
grpcurl -plaintext -import-path api/proto -proto user/v1/user.proto \
  -H "authorization: Bearer $ACCESS_TOKEN" \
  -d '{"name":"Cara","email":"cara@example.com","password":"password123"}' \
  localhost:9090 user.v1.UserService/CreateUser
```

```json
{
  "id": "6b114918915c6490b5afab76",
  "name": "Cara",
  "email": "cara@example.com",
  "createdAt": "2026-12-03T10:48:56.061Z"
}
```

```bash
grpcurl -plaintext -import-path api/proto -proto user/v1/user.proto \
  -H "authorization: Bearer $ACCESS_TOKEN" \
  -d '{"id":"6b114918915c6490b5afab76"}' \
  localhost:9090 user.v1.UserService/GetUser
```

The server uses plaintext. In production, put TLS in front of it (or add TLS credentials to the server).

## Bruno collection

[bruno/](bruno) is a [Bruno](https://www.usebruno.com) collection with 19 requests that follow the flow above: register, login, CRUD, refresh, re-use detection and logout. Open the folder in Bruno, choose the `local` environment, and run the requests in order. Scripts store the email, user IDs and tokens between requests, and each request has assertions on the status code.

With the command line tool: `cd bruno && npx @usebruno/cli run --env local`.

## Project structure

The code follows ports and adapters (hexagonal architecture): business rules do not import Fiber, MongoDB or gRPC.

```text
cmd/api/                 main: reads config, wires everything, graceful shutdown
internal/domain/         User, RefreshToken and the domain errors (imports nothing)
internal/service/        business rules and the ports (interfaces) they need
  user.go                register, get, list, update, delete, authenticate
  auth.go                login, refresh rotation, reuse detection, logout
  ports.go               UserRepository, RefreshTokenStore, PasswordHasher, TokenIssuer, Clock
internal/adapter/
  http/                  Fiber: routes, JSON, error mapping, logging, JWT middleware
  grpcapi/               gRPC server and token interceptor (generated code in userpb/)
  mongodb/               user repository, refresh token store, indexes
  jwt/                   HS256 token issuer and verifier
  bcrypt/                password hasher
internal/worker/         background job that logs the user count every 10 seconds
internal/config/         environment variables
api/proto/               .proto files
bruno/                   Bruno collection
```

Dependencies point inward: adapters know the service layer, the service layer knows only the domain.

## Testing

```bash
make test                # unit tests, no database needed
go test -race ./...      # with the race detector
make test-integration    # starts MongoDB with docker compose and runs the integration tests
golangci-lint run ./...  # optional, golangci-lint v2 built with Go 1.26 or newer
```

- Business rules are tested against in-memory fakes of the repository, token store, hasher, clock and token issuer (so MongoDB is mocked, as the brief asks).
- The HTTP and gRPC adapters are tested with fake services, through Fiber's `app.Test` and an in-memory gRPC connection.
- The integration tests (build tag `integration`) run the real MongoDB repositories and the whole login and refresh flow. They use a throw-away database per test and include concurrency checks: 20 simultaneous registrations of one email, and 20 simultaneous refreshes of one token, must each have exactly one winner.
- Coverage is 100% for the worker, bcrypt and config, about 99% for the service layer, and above 90% for the HTTP, gRPC and JWT adapters (about 83% for the MongoDB adapter, from the integration tests). `cmd/api` has no unit tests because it only wires things together.

## Design decisions and assumptions

See [ASSUMPTIONS.md](ASSUMPTIONS.md). The main ones: Fiber instead of `net/http`; unique email enforced by a MongoDB index (not only by a check in code); rotating opaque refresh tokens with re-use detection; one generic error for every login failure; no roles, so any signed-in user can manage any user.

## Part 2: Lottery Search System

The design proposal (storage choice, wildcard indexing, atomic allocation with `FOR UPDATE SKIP LOCKED`, performance analysis) is in [LOTTERY_DESIGN.md](LOTTERY_DESIGN.md).
