# Stage 1: Build frontend static SPA bundle natively on host arch
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder

WORKDIR /src/web
RUN corepack enable && corepack prepare pnpm@10.32.1 --activate

COPY web/package.json web/pnpm-lock.yaml* ./
ENV PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1
RUN pnpm install --frozen-lockfile

COPY web/ ./
RUN pnpm build

# Stage 2: Cross-compile static Go backend binary natively on host arch
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS backend-builder
ARG TARGETOS=linux
ARG TARGETARCH

WORKDIR /src/backend
RUN apk add --no-cache git ca-certificates

COPY backend/go.mod backend/go.sum ./
RUN go mod download

COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} GOFLAGS=-p=4 go build -trimpath -ldflags="-s -w" -o /out/bryfo ./cmd/bryfo

# Stage 3: Minimal non-root runtime image
FROM alpine:3.24

RUN apk add --no-cache ca-certificates tzdata wget && \
    addgroup -S bryfo && adduser -S bryfo -G bryfo && \
    mkdir -p /data/blobs /srv/web && chown -R bryfo:bryfo /data /srv/web

COPY --from=backend-builder /out/bryfo /usr/local/bin/bryfo
COPY --from=web-builder /src/web/dist /srv/web

USER bryfo
EXPOSE 8080
ENV LISTEN_ADDR=":8080" \
    WEB_DIST_DIR="/srv/web"
HEALTHCHECK --interval=15s --timeout=5s --start-period=15s --retries=3 CMD sh -c 'addr="${WORKER_METRICS_ADDR:-${LISTEN_ADDR:-:8080}}"; port="${addr##*:}"; wget -qO- "http://127.0.0.1:${port:-8080}/healthz" >/dev/null || exit 1'
ENTRYPOINT ["/usr/local/bin/bryfo"]
