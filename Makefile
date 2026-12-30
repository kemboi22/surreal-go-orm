# Connection settings can live in a .env file next to this Makefile.
-include .env
export SURREALDB_URL SURREALDB_NS SURREALDB_DB SURREALDB_USER SURREALDB_PASS SURREALDB_AUTH_LEVEL MIGRATIONS_DIR

SURREALORM ?= go run ./cmd/surrealorm

.PHONY: help test migrate-init migrate-create migrate-up migrate-down migrate-status migrate-unlock

help: ## Show this help
	@grep -hE '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F ':.*## ' '{printf "  %-16s %s\n", $$1, $$2}'

test: ## Run the unit tests
	go test ./...

migrate-init: ## Create the namespace and database
	@$(SURREALORM) init

migrate-create: ## Create a migration: make migrate-create name=create_user
	@test -n "$(name)" || { echo "usage: make migrate-create name=create_user"; exit 1; }
	@$(SURREALORM) create "$(name)"

migrate-up: ## Run pending migrations
	@$(SURREALORM) up

migrate-down: ## Roll back the latest batch
	@$(SURREALORM) down

migrate-status: ## Show which migrations have run
	@$(SURREALORM) status

migrate-unlock: ## Clear the lock left by a crashed run
	@$(SURREALORM) unlock
