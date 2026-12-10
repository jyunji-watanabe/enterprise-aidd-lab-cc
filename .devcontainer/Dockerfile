FROM mcr.microsoft.com/devcontainers/go:1-1.24-bookworm

# The base image ships Yarn's apt repo, whose signing key has expired; that breaks
# `apt-get update` in dev container features. The project uses npm, so drop it.
RUN rm -f /etc/apt/sources.list.d/yarn.list

# OpenShift CLI (oc, plus the bundled kubectl) for deploying to the Developer Sandbox / ROSA.
# Pinned version and checksums from https://mirror.openshift.com/pub/openshift-v4/clients/ocp/<version>/sha256sum.txt
# Keep within one minor version of the cluster (`oc version` shows both).
ARG OC_VERSION=5.0.1
ARG OC_SHA256_AMD64=9be0ad418ece7aa19fbb99a9259a800c4d234d08766c9b782eb321659b9c59e8
ARG OC_SHA256_ARM64=77a0e93ef62716fcf057a5d336a7f715c066013df792241489df7b0da18a92f4
RUN set -eux; \
    arch="$(dpkg --print-architecture)"; \
    case "$arch" in \
      amd64) file="openshift-client-linux-${OC_VERSION}.tar.gz"; sum="$OC_SHA256_AMD64" ;; \
      arm64) file="openshift-client-linux-arm64-${OC_VERSION}.tar.gz"; sum="$OC_SHA256_ARM64" ;; \
      *) echo "unsupported architecture: $arch" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/oc.tar.gz "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/${OC_VERSION}/${file}"; \
    echo "${sum}  /tmp/oc.tar.gz" | sha256sum -c -; \
    tar -xzf /tmp/oc.tar.gz -C /usr/local/bin oc kubectl; \
    rm /tmp/oc.tar.gz; \
    oc version --client
