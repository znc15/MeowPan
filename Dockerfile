# syntax=docker/dockerfile:1.7
# Multi-arch (linux/amd64 + linux/arm64 for Oracle Cloud Ampere A1) Cloudreve-style single binary image

FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src/app
COPY app/package.json app/package-lock.json ./
RUN npm ci
COPY app/ ./
ARG VITE_API_BASE_URL=""
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY api/openapi.yaml ./api/openapi.yaml
COPY server/go.mod server/go.sum ./server/
WORKDIR /src/server
# Allow Go toolchain auto-upgrade if go.mod targets newer Go version
ENV GOTOOLCHAIN=auto
RUN go mod download
COPY server/ ./
COPY --from=web-builder /src/app/dist ./web/dist
COPY api/openapi.yaml ./web/openapi.yaml
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -tags embedweb -trimpath -ldflags="-s -w" -o /out/meowpan ./cmd/meowpan

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata curl && \
    adduser -D -u 10001 meowpan && \
    mkdir -p /data && chown -R meowpan:meowpan /data
WORKDIR /app
COPY --from=go-builder /out/meowpan /usr/local/bin/meowpan
USER meowpan
ENV MEOWPAN_ADDR=0.0.0.0:8080 \
    MEOWPAN_ROLE=all \
    MEOWPAN_WEB_MODE=embedded \
    MEOWPAN_DATA_DIR=/data
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -fsS http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/meowpan"]
CMD ["--role=all"]
