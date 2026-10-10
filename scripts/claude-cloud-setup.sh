#!/usr/bin/env bash
# SessionStart hook (.claude/settings.json): runs setup-dev.sh in Claude Code cloud sessions only.
# Output goes to a log file because a SessionStart hook's stdout is added to Claude's context.
[ "${CLAUDE_CODE_REMOTE:-}" = "true" ] || exit 0

LOG=/tmp/setup-dev.log
# Install golangci-lint somewhere already on PATH.
if GOLANGCI_LINT_BIN_DIR=/usr/local/bin bash "$(dirname "$0")/setup-dev.sh" >"$LOG" 2>&1; then
  echo "Dev environment set up by scripts/setup-dev.sh (log: $LOG)."
else
  echo "scripts/setup-dev.sh failed; see $LOG. Tell the user before relying on make lint/test/e2e."
fi
exit 0
