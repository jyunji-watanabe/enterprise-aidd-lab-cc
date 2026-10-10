#!/usr/bin/env bash
# Installs the dev tools and dependencies needed for `make check` on Linux.
# Shared by the dev container, cloud coding agents (Copilot, Claude Code) and manual setup.
# Expects Go (version from backend/go.mod) and Node 22 to be installed already.
set -euo pipefail
cd "$(dirname "$0")/.."

# Must match the version pinned in .github/workflows/ci.yml.
GOLANGCI_LINT_VERSION=v2.14.0

# Override where golangci-lint is installed (default: $(go env GOPATH)/bin).
GOBIN_DIR="${GOLANGCI_LINT_BIN_DIR:-$(go env GOPATH)/bin}"
if "$GOBIN_DIR/golangci-lint" version 2>/dev/null | grep -q "version ${GOLANGCI_LINT_VERSION#v} "; then
  echo "==> golangci-lint ${GOLANGCI_LINT_VERSION} already installed"
else
  echo "==> golangci-lint ${GOLANGCI_LINT_VERSION}"
  # Installer pinned to the same tag; it verifies the binary's checksum.
  curl -sSfL "https://raw.githubusercontent.com/golangci/golangci-lint/${GOLANGCI_LINT_VERSION}/install.sh" \
    | sh -s -- -b "$GOBIN_DIR" "${GOLANGCI_LINT_VERSION}"
fi

echo "==> Go modules + npm packages"
make setup

echo "==> Playwright Chromium (for make e2e)"
(cd frontend && npx playwright install --with-deps chromium)

echo "Done. Try: make run   (or make dev-backend + make dev-frontend)"
