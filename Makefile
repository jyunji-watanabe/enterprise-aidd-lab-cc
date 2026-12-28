# Single entry point for building, running and checking the project.
SHELL := /bin/bash
export GOTOOLCHAIN ?= local

BACKEND  := backend
FRONTEND := frontend
DB       ?= $(BACKEND)/data/expense.db
ADDR     ?= :8080

.PHONY: help setup build run dev-backend dev-frontend seed remind reset-db \
        lint lint-backend lint-frontend format typecheck \
        test test-backend test-frontend coverage e2e check clean docker-up \
        oc-check oc-deploy oc-build oc-url

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

setup: ## Install dependencies (Go modules, npm packages)
	cd $(BACKEND) && go mod download
	cd $(FRONTEND) && npm ci

build: ## Build the frontend bundle and the backend binary (bin/expense)
	cd $(FRONTEND) && npm run build
	cd $(BACKEND) && go build -o ../bin/expense ./cmd/expense

run: build ## Build and start the app on http://localhost:8080 (seeds an empty DB)
	./bin/expense serve -addr $(ADDR) -db $(DB) -static $(FRONTEND)/dist

dev-backend: ## Run the API only (use with dev-frontend for hot reload)
	cd $(BACKEND) && go run ./cmd/expense serve -addr $(ADDR) -db data/expense.db

dev-frontend: ## Run the Vite dev server on :5173 (proxies /api to :8080)
	cd $(FRONTEND) && npm run dev

seed: ## Seed the database if it is empty
	cd $(BACKEND) && go run ./cmd/expense seed -db data/expense.db

remind: ## Run the unapproved-claims reminder batch once (CLI)
	cd $(BACKEND) && go run ./cmd/expense remind -db data/expense.db

reset-db: ## Delete the local database (it is re-seeded on next start)
	rm -f $(BACKEND)/data/expense.db*

lint: lint-backend lint-frontend ## Run all linters / static analysis

lint-backend: ## golangci-lint (govet, staticcheck, gosec, errcheck, revive, ...)
	cd $(BACKEND) && go vet ./... && golangci-lint run ./...

lint-frontend: ## ESLint (typescript-eslint strict, type-aware) + Prettier check
	cd $(FRONTEND) && npm run lint && npm run format:check

typecheck: ## TypeScript type check
	cd $(FRONTEND) && npm run typecheck

format: ## Auto-format Go and TS code
	cd $(BACKEND) && gofmt -w .
	cd $(FRONTEND) && npm run format

test: test-backend test-frontend ## Run all unit / integration tests

test-backend: ## Go unit + integration tests (race detector)
	cd $(BACKEND) && go test -race -count=1 ./...

test-frontend: ## Vitest unit/component tests
	cd $(FRONTEND) && npm test

coverage: ## Test coverage reports
	cd $(BACKEND) && go test -count=1 -coverprofile=coverage.out ./... && go tool cover -func=coverage.out | tail -1
	cd $(FRONTEND) && npm run test:coverage

e2e: ## Playwright end-to-end tests against the real server (fresh seeded DB)
	cd $(FRONTEND) && npm run e2e

check: lint typecheck test e2e ## Everything CI runs

docker-up: ## Build and start with docker compose
	docker compose up --build

clean: ## Remove build outputs
	rm -rf bin $(FRONTEND)/dist $(FRONTEND)/coverage $(FRONTEND)/test-results $(FRONTEND)/playwright-report $(BACKEND)/coverage.out

# --- OpenShift (Developer Sandbox) — see docs/openshift-deploy.md --------------
OC_OVERLAY ?= sandbox
OC_ENV     := deploy/overlays/$(OC_OVERLAY)/local.env
-include $(OC_ENV)

# The repository the cluster builds: this clone's `origin` (so a fork builds the fork), as an
# HTTPS URL without credentials. BUILD_GIT_URL / BUILD_GIT_REF in local.env override it.
BUILD_GIT_URL ?=
BUILD_GIT_REF ?=
ORIGIN_GIT_URL = $(shell git remote get-url origin 2>/dev/null | sed -E \
  -e 's,^(ssh|https)://([^/@]*@)?,https://,' -e 's,^[^/@]+@([^:/]+):,https://\1/,')
SOURCE_GIT_URL = $(or $(strip $(BUILD_GIT_URL)),$(ORIGIN_GIT_URL))
# Replace `uri:` / `ref:` only inside the rendered BuildConfig document.
SED_GIT_URL = /^kind: BuildConfig$$/,/^---/s|^\( *uri: \).*|\1$(SOURCE_GIT_URL)|
SED_GIT_REF = /^kind: BuildConfig$$/,/^---/s|^\( *ref: \).*|\1$(BUILD_GIT_REF)|

oc-check:
	@test -n "$(NAMESPACE)" || { echo "NAMESPACE is not set: copy $(OC_ENV).example to $(OC_ENV) and fill it in"; exit 1; }
	@oc whoami >/dev/null || { echo "Not logged in: run the 'oc login --token=... --server=...' command from the web console"; exit 1; }

oc-deploy: oc-check ## Apply the Kustomize overlay (OC_OVERLAY=sandbox) to NAMESPACE from local.env
	@case "$(SOURCE_GIT_URL)" in https://?*) ;; \
	  *) echo "No HTTPS Git URL to build from: set BUILD_GIT_URL in $(OC_ENV)"; exit 1;; esac
	@echo "The cluster will build from $(SOURCE_GIT_URL) (branch: $(or $(BUILD_GIT_REF),as in buildconfig.yaml))"
	@set -o pipefail; oc kustomize deploy/overlays/$(OC_OVERLAY) \
	  | sed -e '$(SED_GIT_URL)' $(if $(BUILD_GIT_REF),-e '$(SED_GIT_REF)') \
	  | oc apply -n $(NAMESPACE) -f -

oc-build: oc-check ## Build the image in the cluster from the committed HEAD (triggers a rollout)
	@# --wait makes a failed build fail this target (--follow alone exits 0).
	oc start-build expense --from-repo=. --follow --wait -n $(NAMESPACE)
	@# The image trigger updates the Deployment asynchronously: wait until it references
	@# the image just built, so rollout status checks the new revision, not the old one.
	@set -e; \
	ref=$$(oc get istag expense:latest -n $(NAMESPACE) -o jsonpath='{.image.dockerImageReference}'); \
	echo "Waiting for deployment/expense to use $${ref##*@}"; \
	for i in $$(seq 1 60); do \
	  cur=$$(oc get deployment/expense -n $(NAMESPACE) -o jsonpath='{.spec.template.spec.containers[?(@.name=="expense")].image}'); \
	  [ "$$cur" = "$$ref" ] && break; \
	  [ $$i -eq 60 ] && { echo "Timed out: deployment/expense still uses $$cur"; exit 1; }; \
	  sleep 2; \
	done
	oc rollout status deployment/expense -n $(NAMESPACE) --timeout=5m

oc-url: oc-check ## Print the app URL (generated Route host)
	@oc get route expense -n $(NAMESPACE) -o jsonpath='https://{.spec.host}{"\n"}'
