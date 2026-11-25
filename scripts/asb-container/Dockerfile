# syntax=docker/dockerfile:1
# Bookworm's glibc 2.36 runs on the Ubuntu 24.04 ASB guest (glibc 2.39).
# Keep Go aligned with backend/go.mod; build validation rejects version drift.
FROM golang:1.27.4-bookworm@sha256:b754301872c53d3dff666ec39e3fae971dc6f5ecd5a9b01fdefabbebb0f59901 AS go-toolchain
FROM node:24.22.3-bookworm-slim@sha256:32e57b5784e8875d2cc0112dcaf13f9100f2d0d9446187808738e99aee29a5a2 AS tools
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential bison pkg-config ca-certificates python3 util-linux git \
    && rm -rf /var/lib/apt/lists/*
COPY --from=go-toolchain /usr/local/go /usr/local/go
ENV PATH="/usr/local/go/bin:${PATH}" GOTOOLCHAIN=local GOPATH=/go CGO_ENABLED=0 GOOS=linux GOARCH=amd64 NODE_USE_ENV_PROXY=1
WORKDIR /work

# Independent stages let backend-only edits reuse the complete native runtime.
FROM tools AS tmux
COPY frontend/scripts/build-tmux.mjs frontend/scripts/tmux-version.mjs frontend/scripts/
RUN --mount=type=cache,target=/work/.cache/bundled-tmux \
    node frontend/scripts/build-tmux.mjs

FROM tools AS acp
COPY frontend/acp-runtime/ frontend/acp-runtime/
COPY frontend/scripts/build-acp-runtime.mjs frontend/scripts/build-acp-runtime-helpers.mjs frontend/scripts/
RUN --mount=type=cache,target=/root/.npm node frontend/scripts/build-acp-runtime.mjs

FROM tools AS daemon
COPY backend/go.mod backend/go.sum backend/
RUN --mount=type=cache,target=/go/pkg/mod cd backend && go mod download
COPY backend/ backend/
COPY scripts/asb-container/package.py scripts/asb-container/package.py
ARG SOURCE_COMMIT
ARG SOURCE_VERSION
ARG SOURCE_DATE
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    python3 scripts/asb-container/package.py daemon

FROM tools AS browser
COPY scripts/asb-browser/ scripts/asb-browser/
RUN --mount=type=cache,target=/work/.cache/browser \
    python3 scripts/asb-browser/prepare.py /work/resources/browser --cache /work/.cache/browser

FROM tools AS package
COPY --from=daemon /work/resources/daemon/ resources/daemon/
COPY --from=acp /work/frontend/resources/acp-runtime/ resources/acp-runtime/
COPY --from=tmux /work/frontend/tmux/ resources/tmux/
COPY --from=browser /work/resources/browser/ resources/browser/
COPY scripts/asb-container/package.py scripts/asb-container/package.py
ARG SOURCE_COMMIT
ARG SCHEMA_COMPATIBILITY
RUN python3 scripts/asb-container/package.py package

# Export files; no image, registry push, Electron, or ASB runtime container.
FROM scratch AS bundle
COPY --from=package /work/artifacts/ /
