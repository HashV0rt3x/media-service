SHELL := /bin/bash
.DEFAULT_GOAL := help

GO        ?= go
# docker if its daemon is reachable, otherwise podman (rootless podman works through the
# docker-compose plugin). Override with `make DOCKER=…`.
DOCKER    ?= $(shell docker info >/dev/null 2>&1 && echo docker || { command -v podman >/dev/null 2>&1 && echo podman || echo docker; })
COMPOSE   ?= $(DOCKER) compose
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

# ---- local stack (docker-compose.yml) ------------------------------------------------------------

.PHONY: init-env
init-env: ## Create .env from .env.example with random dev secrets (only if .env is missing)
	@if [ -f .env ]; then echo ".env exists (not touched)"; exit 0; fi; \
	command -v openssl >/dev/null || { echo "openssl is required to generate secrets"; exit 1; }; \
	sock=/var/run/docker.sock; oom=0; \
	if [ "$(DOCKER)" = podman ]; then \
	  sock="$${XDG_RUNTIME_DIR:-/run/user/$$(id -u)}/podman/podman.sock"; oom=500; \
	  systemctl --user start podman.socket 2>/dev/null || true; fi; \
	umask 077; awk -v pg="$$(openssl rand -hex 24)" -v sl="$$(openssl rand -hex 32)" -v tk="$$(openssl rand -hex 32)" \
	  -v wk="$$(openssl rand -hex 32)" -v ap="$$(openssl rand -hex 16)" -v gp="$$(openssl rand -hex 16)" \
	  -v rp="$$(openssl rand -hex 24)" -v sock="$$sock" -v oom="$$oom" -F= 'BEGIN{OFS="="} \
	  $$1=="POSTGRES_PASSWORD"{$$2=pg} $$1=="SECURE_LINK_SECRET"{$$2=sl} $$1=="TOKEN_SECRET"{$$2=tk} \
	  $$1=="WEBHOOK_ENCRYPTION_KEY"{$$2=wk} $$1=="ADMIN_PASSWORD"{$$2=ap} $$1=="GRAFANA_ADMIN_PASSWORD"{$$2=gp} \
	  $$1=="RESTIC_PASSWORD"{$$2=rp} $$1=="DOCKER_SOCK"{$$2=sock} $$1=="OOM_SCORE_ADJ"{$$2=oom} {print}' .env.example > .env; \
	echo "created .env for $(DOCKER) (admin $$(grep ^ADMIN_EMAIL= .env | cut -d= -f2); passwords are in .env)"

.env:
	@$(MAKE) --no-print-directory init-env

# Rootless podman serves the Docker API (used by docker-compose) on a user socket that is not
# started by default, e.g. after a reboot.
.PHONY: engine
engine:
	@if [ "$(DOCKER)" = podman ]; then systemctl --user start podman.socket 2>/dev/null || true; fi

# `up --wait` treats every exited container as a failure unless another service depends on it,
# so: wait for all services except the one-shot init to be healthy, then run init to completion
# and show its summary (admin URL, API key, embed URL). $(1) = profile flags.
define start_stack
	$(COMPOSE) $(1) up -d --build --wait --wait-timeout 900 \
	  $$($(COMPOSE) $(1) config --services 2>/dev/null | grep -vx init | tr '\n' ' ')
	$(COMPOSE) $(1) up -d --no-recreate init
	@$(COMPOSE) wait init >/dev/null 2>&1; rc=$$?; \
	$(COMPOSE) logs --no-log-prefix init 2>/dev/null | sed -n '/^=====/,$$p' | tail -n 16; \
	if [ $$rc -ne 0 ]; then $(COMPOSE) logs --no-log-prefix --tail=30 init; echo "init failed, see: $(COMPOSE) logs init"; exit 1; fi
endef

.PHONY: up
up: .env engine ## Start the core stack (postgres, migrate, api + /admin, worker, nginx, init)
	$(call start_stack,)

.PHONY: up-full
up-full: .env engine ## Start everything: core + monitoring + backups
	$(call start_stack,--profile full)

.PHONY: down
down: engine ## Stop all services (volumes and data are kept)
	$(COMPOSE) --profile full down

.PHONY: logs
logs: engine ## Follow the logs of all services
	$(COMPOSE) --profile full logs -f --tail=100

.PHONY: ps
ps: engine ## Service status and health
	$(COMPOSE) --profile full ps

.PHONY: demo
demo: .env engine ## Print admin URL, API key and fresh demo embed/HLS URLs (re-runs the idempotent init)
	@$(COMPOSE) run --rm --no-deps init | sed -n '/^=====/,$$p'

.PHONY: reset
reset: ## Stop everything and DELETE all volumes (asks for confirmation)
	@read -r -p "Delete ALL data of project '$$(grep ^COMPOSE_PROJECT_NAME= .env 2>/dev/null | cut -d= -f2)' (database, videos, metrics, backups)? Type yes: " ans; \
	if [ "$$ans" = yes ]; then $(COMPOSE) --profile full down -v --remove-orphans; else echo "aborted, nothing deleted"; fi

# ---- build, test, lint ---------------------------------------------------------------------------

.PHONY: build
build: ## Build all binaries into ./bin
	$(GO) build -trimpath -o bin/ ./cmd/...

# Per package. go test's default of 10 minutes is close to what internal/admin needs on a busy machine.
TEST_TIMEOUT ?= 30m

.PHONY: test
test: ## Unit tests (+ integration tests when TEST_DATABASE_URL is set) and the e2e scripts' own unit tests
	TEST_DATABASE_URL=$(TEST_DATABASE_URL) $(GO) test -race -count=1 -timeout $(TEST_TIMEOUT) ./...
	python3 -I -m unittest discover -s e2e -p '*_test.py'

.PHONY: test-integration
test-integration: .env engine ## Start Postgres and run all tests against it
	$(COMPOSE) up -d --build --wait postgres
	set -a; source .env; set +a; \
	TEST_DATABASE_URL="postgres://media:$${POSTGRES_PASSWORD}@127.0.0.1:$${POSTGRES_PORT:-55432}/media?sslmode=disable" \
	$(GO) test -race -count=1 -timeout $(TEST_TIMEOUT) -p 1 ./...

# The nginx image (deploy/nginx) against curl: /hls/ signatures, link modes and the Fetch Metadata
# origin lock for every header combination, the secret check (ADR 0018). Needs docker or podman.
NGINX_TEST_IMAGE ?= media-service-nginx:test

.PHONY: test-nginx
test-nginx: engine ## Run the nginx image's /hls/ rules against curl (link modes, origin lock, secret check)
	$(DOCKER) build -q -t $(NGINX_TEST_IMAGE) deploy/nginx >/dev/null
	TEST_NGINX_IMAGE=$(NGINX_TEST_IMAGE) TEST_NGINX_ENGINE=$(DOCKER) $(GO) test -count=1 ./deploy/nginx/

.PHONY: docs-html
docs-html: ## Generate docs-site/integration.html from the API specs, examples and guides
	$(GO) run ./tools/gendocs

.PHONY: docs-check
docs-check: ## Fail if docs-site/integration.html is not the generator's output
	$(GO) run ./tools/gendocs -check

# Runs every curl example of docs-site/integration.html against the running stack and checks the
# documented status (CI job docs-e2e). The stack needs COMPAT_API_HOST=127.0.0.2:<port>,
# COMPAT_UPLOADER_HOST=127.0.0.3:<port> and COMPAT_PLAYER_HOST=127.0.0.4:<port> in .env.
# Creates a test tenant and test data: development and CI stacks only.
DOCS_PORT  ?= 8000
DOCS_FILES ?= lesson.mp4=testdata/docs_lesson.mp4,lesson.uz.srt=testdata/docs_lesson.uz.srt,lesson.ru.m4a=testdata/audio_8s.m4a

.PHONY: docs-e2e
docs-e2e: engine ## Run the documentation page's curl examples against the local stack (dev/CI only)
	@set -euo pipefail; ctl() { $(COMPOSE) exec -T api mediactl "$$@"; }; \
	t=$$(ctl tenant create --name "Docs e2e $$(date +%s)" --domains lms.example.com | jq -er '.ID // .id'); \
	key=$$(ctl apikey create --tenant "$$t" --name docs-e2e | jq -er .api_key); \
	tok=$$(ctl compat-token create --tenant "$$t" --name docs-e2e | jq -er .token); \
	ctl tenant set-compat --id "$$t" --tokenless-embed --stable-hls-link >/dev/null; \
	BASE_URL=http://127.0.0.1:$(DOCS_PORT) API_KEY="$$key" COMPAT_TOKEN="$$tok" \
	COMPAT_API=http://127.0.0.2:$(DOCS_PORT) COMPAT_UPLOADER=http://127.0.0.3:$(DOCS_PORT) \
	PLAYER=http://127.0.0.4:$(DOCS_PORT) $(GO) run ./tools/docsrun -page docs-site/integration.html -map "$(DOCS_FILES)"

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

# ---- browser, load and security checks -----------------------------------------------------------

E2E_IMAGE    ?= localhost/media-e2e:latest
E2E_BROWSERS ?= desktop-chrome desktop-firefox desktop-webkit mobile-chrome-pixel7 mobile-safari-iphone15

.PHONY: e2e
e2e: ## Browser e2e of the embed player, one container per browser (MEDIA_API_KEY, MEDIA_VIDEO_ID)
	@for b in $(E2E_BROWSERS); do \
	  $(DOCKER) run --rm --timeout 300 --network host -e E2E_ONLY=$$b -e MEDIA_API_KEY -e MEDIA_VIDEO_ID \
	    -e MEDIA_BASE_URL=$${MEDIA_BASE_URL:-http://localhost:8000} -v $(CURDIR)/e2e:/e2e:ro,z \
	    $(E2E_IMAGE) python3 /e2e/player_e2e.py >/dev/null || { echo "FAIL $$b"; exit 1; }; echo "ok   $$b"; \
	done

# The admin panel's browser suites, each on its own isolated stack (e2e/run_admin_stack.sh: a
# throwaway Postgres container, api, a worker for the suites that transcode, a TLS proxy; never the
# dev stack or its database) in Chrome, Firefox and WebKit from the localhost/media-e2e:latest
# image (e2e/Containerfile; podman). Not in CI: about 30 minutes. The stacks share fixed ports and
# a container name, so run one at a time. Pick suites with E2E_ADMIN="finder views", browsers with
# BROWSERS="chrome webkit". Each suite's log and its api's warnings and errors (<suite>-api.log,
# for a failure that does not repeat) are in $(E2E_ADMIN_WORK)/logs.
E2E_ADMIN      ?= finder views upload_manager upload_reload_small folder_upload sidecar_upload admin test_links oqim brand
E2E_ADMIN_WORK ?= $(HOME)/.cache/media-e2e-admin

.PHONY: e2e-admin
e2e-admin: ## Admin panel browser suites on isolated stacks (not in CI; E2E_ADMIN=…, BROWSERS=…)
	@fx=$(E2E_ADMIN_WORK)/fixture; mkdir -p "$$fx" $(E2E_ADMIN_WORK)/logs; \
	[ -d "$$fx/Kurs" ] || python3 -I e2e/make_folder_fixture.py "$$fx" >/dev/null || exit 1; \
	[ -d "$$fx/Tillar" ] || python3 -I e2e/make_sidecar_fixture.py "$$fx" >/dev/null || exit 1; \
	failed=; for s in $(E2E_ADMIN); do \
	  case $$s in \
	    finder|views) set -- SEED_SQL=e2e/finder_seed.sql;; \
	    upload_manager|upload_reload_small) set -- MBPS=4;; \
	    folder_upload|sidecar_upload|test_links) set -- WORKER=1;; \
	    admin) set -- WORKER=1 SEED_SQL=e2e/admin_seed.sql;; \
	    brand) set -- "BRAND_NAME=Sinov Markaz" BRAND_LOGO_FILE=$(CURDIR)/e2e/brand_probe.svg "E2E_ARGS=Sinov Markaz";; \
	    *) set --;; \
	  esac; \
	  log=$(E2E_ADMIN_WORK)/logs/$$s.log; \
	  if env WORK=$(E2E_ADMIN_WORK) "$$@" e2e/run_admin_stack.sh e2e/$${s}_e2e.py >"$$log" 2>&1; then \
	    echo "ok   $$s ($$(grep -c '^# ok' "$$log") checks)"; \
	  else echo "FAIL $$s (log: $$log)"; grep -E '^(== |# FAIL)' "$$log" | head -20; failed="$$failed $$s"; fi; \
	  cp $(E2E_ADMIN_WORK)/api.log $(E2E_ADMIN_WORK)/logs/$$s-api.log 2>/dev/null || true; \
	done; [ -z "$$failed" ] || { echo "failed:$$failed"; exit 1; }

# Every admin page in Chrome, Firefox and WebKit with the design checks of e2e/oqim_shots.py (scenes
# in docs/admin-screenshots/v4/README.md), one browser per isolated stack (the seed names the tenant
# as in the mockups). PNG files in $(E2E_SHOTS_DIR), not in git (git keeps a few key scenes): CI
# uploads the full set as the admin-screenshots-v4 artifact (.github/workflows/admin-shots.yml).
E2E_SHOTS_DIR ?= $(HOME)/.cache/media-e2e-shots/v4

.PHONY: e2e-shots
e2e-shots: ## Every admin page, desktop and phone, light and dark, with design checks (PNG in E2E_SHOTS_DIR)
	@fx=$(E2E_ADMIN_WORK)/fixture; mkdir -p "$$fx" $(E2E_ADMIN_WORK)/logs "$(E2E_SHOTS_DIR)"; \
	[ -d "$$fx/Kurs" ] || python3 -I e2e/make_folder_fixture.py "$$fx" >/dev/null || exit 1; \
	failed=; for b in $${BROWSERS:-chrome firefox webkit}; do \
	  log=$(E2E_ADMIN_WORK)/logs/shots-$$b.log; rm -f "$(E2E_SHOTS_DIR)"/$$b-*.png; \
	  if env WORK=$(E2E_ADMIN_WORK) SHOTS="$(E2E_SHOTS_DIR)" BROWSERS=$$b MBPS=8 SEED_SQL=e2e/v4_seed.sql \
	      SEED_CMD="PREVIEW_HLS=all python3 e2e/preview_media.py" e2e/run_admin_stack.sh e2e/oqim_shots.py >"$$log" 2>&1; then \
	    echo "ok   $$b ($$(grep -c '^# ok' "$$log") checks, $$(ls "$(E2E_SHOTS_DIR)" | grep -c "^$$b-") shots)"; \
	  else echo "FAIL $$b (log: $$log)"; grep -E '^(== |# FAIL)' "$$log" | head -20; failed="$$failed $$b"; fi; \
	  cp $(E2E_ADMIN_WORK)/api.log $(E2E_ADMIN_WORK)/logs/shots-$$b-api.log 2>/dev/null || true; \
	done; [ -z "$$failed" ] || { echo "failed:$$failed"; exit 1; }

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
