FROM mcr.microsoft.com/devcontainers/go:1-1.24-bookworm

# The base image ships Yarn's apt repo, whose signing key has expired; that breaks
# `apt-get update` in dev container features. The project uses npm, so drop it.
RUN rm -f /etc/apt/sources.list.d/yarn.list
