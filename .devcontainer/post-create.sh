#!/usr/bin/env bash
# One-time setup after the dev container is created.
set -euo pipefail

# The node_modules volume is created root-owned.
sudo chown -R "$(id -u):$(id -g)" frontend/node_modules

bash scripts/setup-dev.sh
