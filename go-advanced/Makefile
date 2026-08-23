.PHONY: help certs proto build up down logs ps client token psql reset

DB_URL ?= postgres://postgres:postgres@localhost:5432/grpc_advanced?sslmode=disable

help: ## Show available targets
	@grep -hE '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | awk -F':.*?## ' '{printf "  %-10s %s\n", $$1, $$2}'

certs: ## Generate the dev CA + server/client certificates
	./certs/generate.sh

proto: ## Regenerate Go code from the .proto files
	./generate.sh

build: ## Build both service images
	docker compose build

up: ## Start postgres + both services
	docker compose up -d --build
	@echo "order-service    localhost:50051 (plaintext + JWT)"
	@echo "inventory-service localhost:50052 (mTLS)"

down: ## Stop everything (keeps the database volume)
	docker compose down

reset: ## Stop everything and delete the database volume
	docker compose down -v

logs: ## Tail service logs
	docker compose logs -f order-service inventory-service

ps: ## Show container status
	docker compose ps

token: ## Mint a JWT for manual grpcurl calls (make token SUB=bob TTL=24h)
	@set -a; . ./.env; set +a; go run ./cmd/token $(SUB) $(TTL)

client: ## Run the test client from the host against the running services
	set -a; . ./.env; set +a; go run ./cmd/client

psql: ## Open a psql shell on the running database
	docker compose exec postgres psql -U postgres -d grpc_advanced
