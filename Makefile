SHELL := /bin/bash
.DEFAULT_GOAL := help

GO        ?= go
DOCKER    ?= docker
COMPOSE_FILES := -f deploy/docker-compose.yml $(if $(filter podman,$(DOCKER)),-f deploy/compose.podman.yml) $(if $(wildcard deploy/certs/tls.crt),-f deploy/compose.tls.yml)
COMPOSE   ?= $(DOCKER) compose $(COMPOSE_FILES) --env-file deploy/.env
GOLANGCI  ?= golangci-lint
SQLC      ?= sqlc
PLATFORMS ?= linux/amd64,linux/arm64
IMAGE     ?= media-service
TAG       ?= dev

# Integration tests run when TEST_DATABASE_URL is set (see `make test-integration`).
TEST_DATABASE_URL ?=

.PHONY: help
help: ## Show targets
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-18s %s\n",$$1,$$2}'

.PHONY: build
build: ## Build all binaries into ./bin
	$(GO) build -trimpath -o bin/ ./cmd/...

.PHONY: run
run: dev-env ## Run the full stack with docker compose
	$(COMPOSE) up --build

.PHONY: up
up: dev-env ## Start the stack in the background
	$(COMPOSE) up --build -d --wait

.PHONY: down
down: ## Stop the stack
	$(COMPOSE) down

OBS_FILES := -f deploy/docker-compose.observability.yml $(if $(filter podman,$(DOCKER)),-f deploy/compose.podman.observability.yml)
DOCKER_SOCK ?= $(if $(filter podman,$(DOCKER)),$(XDG_RUNTIME_DIR)/podman/podman.sock,/var/run/docker.sock)

.PHONY: obs-up
obs-up: dev-env ## Stack + Prometheus, Alertmanager, Loki, Alloy, Grafana (http://localhost:3000)
	DOCKER_SOCK=$(DOCKER_SOCK) $(COMPOSE) $(OBS_FILES) up --build -d --wait

E2E_IMAGE    ?= localhost/media-e2e:latest
E2E_BROWSERS ?= desktop-chrome desktop-firefox desktop-webkit mobile-chrome-pixel7 mobile-safari-iphone15

.PHONY: e2e
e2e: ## Browser e2e of the embed player, one container per browser (MEDIA_API_KEY, MEDIA_VIDEO_ID)
	@for b in $(E2E_BROWSERS); do \
	  $(DOCKER) run --rm --timeout 300 --network host -e E2E_ONLY=$$b -e MEDIA_API_KEY -e MEDIA_VIDEO_ID \
	    -e MEDIA_BASE_URL=$${MEDIA_BASE_URL:-http://localhost:8000} -v $(CURDIR)/e2e:/e2e:ro,z \
	    $(E2E_IMAGE) python3 /e2e/player_e2e.py >/dev/null || { echo "FAIL $$b"; exit 1; }; echo "ok   $$b"; \
	done

.PHONY: loadtest
loadtest: ## k6 load test: VIEWERS viewers + UPLOADERS uploads (MEDIA_API_KEY, MEDIA_VIDEO_ID of a ready video)
	$(DOCKER) run --rm --network host -e MEDIA_API_KEY -e MEDIA_VIDEO_ID -e VIEWERS=$${VIEWERS:-200} \
	  -e UPLOADERS=$${UPLOADERS:-4} -e HOLD=$${HOLD:-2m} -v $(CURDIR)/deploy/loadtest:/lt:ro,z \
	  -v $(CURDIR)/testdata:/data:ro,z docker.io/grafana/k6:1.8.3 run /lt/k6.js

TRIVY ?= docker.io/aquasec/trivy:0.76.2

.PHONY: security
security: image ## govulncheck + Trivy (HIGH/CRITICAL) on the api and worker images
	govulncheck ./...
	for t in api worker; do \
	  $(DOCKER) save -o /tmp/media-$$t.tar $(IMAGE)-$$t:$(TAG) && \
	  $(DOCKER) run --rm -v /tmp/media-$$t.tar:/img.tar:ro,z $(TRIVY) image --quiet --input /img.tar \
	    --severity HIGH,CRITICAL --ignore-unfixed --exit-code 1 || exit 1; \
	done

.PHONY: test
test: ## Unit tests (+ integration tests when TEST_DATABASE_URL is set)
	TEST_DATABASE_URL=$(TEST_DATABASE_URL) $(GO) test -race -count=1 ./...

.PHONY: test-integration
test-integration: dev-env ## Start Postgres via compose and run all tests against it
	$(COMPOSE) up -d --wait postgres
	set -a; source deploy/.env; set +a; \
	TEST_DATABASE_URL="postgres://media:$${POSTGRES_PASSWORD}@127.0.0.1:$${POSTGRES_PORT:-55432}/media?sslmode=disable" \
	$(GO) test -race -count=1 -p 1 ./...

.PHONY: lint
lint: ## go vet + golangci-lint
	$(GO) vet ./...
	$(GOLANGCI) run ./...

.PHONY: migrate
migrate: ## Apply database migrations (DATABASE_URL must be set)
	$(GO) run ./cmd/mediactl migrate up

.PHONY: sqlc
sqlc: ## Regenerate sqlc code
	$(SQLC) generate -f internal/db/sqlc.yaml

.PHONY: image
image: ## Build api and worker images for the local arch
	$(DOCKER) build -f deploy/Dockerfile --target api -t $(IMAGE)-api:$(TAG) .
	$(DOCKER) build -f deploy/Dockerfile --target worker -t $(IMAGE)-worker:$(TAG) .

.PHONY: image-multiarch
image-multiarch: ## Build multi-arch images with buildx (amd64 + arm64)
	docker buildx build --platform $(PLATFORMS) -f deploy/Dockerfile --target api -t $(IMAGE)-api:$(TAG) .
	docker buildx build --platform $(PLATFORMS) -f deploy/Dockerfile --target worker -t $(IMAGE)-worker:$(TAG) .

.PHONY: dev-tls
dev-tls: ## Self-signed certificate for https://localhost:8443 (enables deploy/compose.tls.yml)
	mkdir -p deploy/certs
	openssl req -x509 -newkey rsa:2048 -nodes -days 365 -subj "/CN=localhost" \
	  -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" -keyout deploy/certs/tls.key -out deploy/certs/tls.crt
	chmod 0644 deploy/certs/tls.key

.PHONY: dev-env
dev-env: deploy/.env ## Generate deploy/.env with random dev secrets (once)

deploy/.env:
	@umask 077; { \
	  echo "POSTGRES_PASSWORD=$$(openssl rand -hex 16)"; \
	  echo "SECURE_LINK_SECRET=$$(openssl rand -hex 32)"; \
	  echo "TOKEN_SECRET=$$(openssl rand -hex 32)"; \
	  echo "WEBHOOK_ENCRYPTION_KEY=$$(openssl rand -hex 32)"; \
	  echo "PUBLIC_BASE_URL=http://localhost:8000"; \
	  echo "HTTP_PORT=8000"; \
	  echo "GRAFANA_ADMIN_PASSWORD=$$(openssl rand -hex 12)"; \
	  echo "RESTIC_PASSWORD=$$(openssl rand -hex 24)"; \
	} > $@
	@echo "generated $@"
