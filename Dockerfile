# syntax=docker/dockerfile:1.7

# Croncrow server image: the React interface is built, embedded into one static
# Go binary, and shipped on a small Alpine base. The agent binary is shipped too
# (/usr/local/bin/croncrow-agent, a few MB): the same image runs the agent in a
# Kubernetes cluster (croncrow-agent kubernetes, see docs/kubernetes.md).
# The server binary is also the command-line client (docs/cli.md): in a
# container, `docker exec croncrow croncrow jobs` talks to the server itself.
#
# The first two stages run on the build machine's own platform
# (--platform=$BUILDPLATFORM) and Go cross-compiles for the target: a
# multi-arch build needs no emulation except for the two RUN lines of the final
# stage.

# ---- web: the interface, built into web/dist ----
# node:24-alpine, pinned by digest (Dependabot updates the tag and digest together)
FROM --platform=$BUILDPLATFORM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---- build: the server, with web/dist embedded ----
# golang:1, pinned by digest
FROM --platform=$BUILDPLATFORM golang:1@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
# CGO_ENABLED=0: the SQLite driver is pure Go, so the binary is fully static.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}" \
    go build -trimpath \
      -ldflags "-s -w -X github.com/achedon12/croncrow/internal/version.Version=${VERSION}" \
      -o /out/croncrow ./cmd/croncrow \
 && CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}" \
    go build -trimpath \
      -ldflags "-s -w -X github.com/achedon12/croncrow/internal/version.Version=${VERSION}" \
      -o /out/croncrow-agent ./cmd/croncrow-agent

# ---- runtime ----
# Alpine rather than distroless: distroless has no shell nor HTTP client, so the
# image could not carry a HEALTHCHECK (the server has no health subcommand of
# its own). Alpine adds ~8 MB for busybox's wget, CA certificates (SMTP and
# webhooks over TLS) and time zones (schedules in the host's local time).
# alpine:3.24, pinned by digest
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

ARG VERSION=dev
LABEL org.opencontainers.image.title="Croncrow" \
      org.opencontainers.image.description="Every scheduled job on every server, on one screen" \
      org.opencontainers.image.source="https://github.com/achedon12/croncrow" \
      org.opencontainers.image.documentation="https://achedon12.github.io/croncrow/" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}"

# apk upgrade: security fixes published since the base image was built.
# A fixed, unprivileged uid/gid (10001) that owns /data: a named volume inherits
# it; a bind-mounted folder must be given to it (chown 10001:10001), or the
# container run with --user matching the folder's owner.
RUN apk upgrade --no-cache \
 && apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 croncrow \
 && adduser -S -D -H -u 10001 -G croncrow -s /sbin/nologin croncrow \
 && mkdir -p /data \
 && chown croncrow:croncrow /data

COPY --from=build /out/croncrow /out/croncrow-agent /usr/local/bin/

ENV CRONCROW_DATA_DIR=/data \
    CRONCROW_DEPLOY=docker
USER 10001:10001
EXPOSE 8080
VOLUME /data

# Port 8080 inside the container: publish it on any host port with -p.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/usr/local/bin/croncrow"]
