# Values in .env (if present) are available to every target below.
-include .env
export

BIN := bin/api
MONGO_HOST_PORT ?= 27017

.DEFAULT_GOAL := help

.PHONY: help build run proto test test-integration vet fmt tidy check up down logs clean

help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*## ' $(firstword $(MAKEFILE_LIST)) | awk 'BEGIN {FS = ":.*## "}; {printf "  %-17s %s\n", $$1, $$2}'

build: ## Build the binary into bin/
	go build -o $(BIN) ./cmd/api

run: ## Run the API on the host (needs JWT_SECRET, e.g. from .env)
	go run ./cmd/api

proto: ## Regenerate gRPC code (needs protoc, protoc-gen-go v1.36.10, protoc-gen-go-grpc v1.5.1)
	protoc -I api/proto \
		--go_out=. --go_opt=module=github.com/pichead/backend-challenge \
		--go-grpc_out=. --go-grpc_opt=module=github.com/pichead/backend-challenge \
		api/proto/user/v1/user.proto

test: ## Run unit tests
	go test ./...

test-integration: ## Run integration tests against MongoDB from docker compose
	docker compose up -d --wait mongo
	MONGO_TEST_URI="mongodb://$(MONGO_USER):$(MONGO_PASSWORD)@127.0.0.1:$(MONGO_HOST_PORT)/?authSource=admin" \
		go test -tags integration -race -count=1 ./internal/adapter/mongodb/...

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
