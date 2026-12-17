# syntax=docker/dockerfile:1
# Build the Vue 3 SPA with Bun, then embed it into the Go executable.
FROM --platform=$BUILDPLATFORM oven/bun:1.3.5-alpine AS frontend
WORKDIR /workspace/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN bun run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder
ARG TARGETOS
ARG TARGETARCH
# VERSION is stamped into the binary (quilldns -version, /api/v1/health, the
# console and the quilldns_build_info metric). CI passes the release tag, or
# <branch>-<7-char commit> for any other build, e.g. main-21afb32.
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /workspace/webassets/dist/ ./webassets/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X github.com/anxuanzi/QuillDNS/internal/buildinfo.Version=${VERSION}" \
    -o /quilldns ./cmd/quilldns \
    && mkdir -p /image-data && chmod 0700 /image-data

# Non-root, no runtime shell, no Bun/Node installation, no external services.
FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="QuillDNS" \
      org.opencontainers.image.description="Self-hosted DNS proxy with integrated management UI and observability" \
      org.opencontainers.image.source="https://github.com/anxuanzi/QuillDNS" \
      org.opencontainers.image.url="https://github.com/anxuanzi/QuillDNS" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=builder /quilldns /quilldns
COPY --chown=nonroot:nonroot --from=builder /image-data /data
WORKDIR /data
USER nonroot:nonroot

# Safe defaults for Linux host-network containers. Override with QUILLDNS_* variables.
# The console listens on all interfaces (QUILLDNS_PASSWORD enables sign-in);
# DNS stays on loopback unless the operator opts in.
ENV QUILLDNS_DATA_PATH=/data/quilldns.db \
    QUILLDNS_DNS_LISTEN=127.0.0.1:1053 \
    QUILLDNS_HTTP_LISTEN=0.0.0.0:8080 \
    QUILLDNS_UPSTREAMS=1.1.1.1:53,8.8.8.8:53 \
    QUILLDNS_ALLOW_NETWORKS=127.0.0.0/8,::1/128

EXPOSE 1053/udp 1053/tcp 8080/tcp
ENTRYPOINT ["/quilldns"]
