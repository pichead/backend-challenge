# Values in .env (if present) are available to every target below.
-include .env
export

BIN := bin/api

.DEFAULT_GOAL := help

.PHONY: help build run test vet fmt tidy check up down logs clean

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-8s %s\n", $$1, $$2}'

build: ## Build the binary into bin/
	go build -o $(BIN) ./cmd/api

run: ## Run the API on the host (needs JWT_SECRET, e.g. from .env)
	go run ./cmd/api

test: ## Run unit tests
	go test ./...

vet: ## Run go vet
	go vet ./...

fmt: ## Format code
	gofmt -w .

tidy: ## Tidy go.mod / go.sum
	go mod tidy

check: fmt vet test ## Format, vet and test

up: ## Build and start API + MongoDB with docker compose
	docker compose up --build -d

down: ## Stop containers (keeps the database volume)
	docker compose down

logs: ## Follow API logs
	docker compose logs -f api

clean: ## Remove build output
	rm -rf bin
