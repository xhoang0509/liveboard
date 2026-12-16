# syntax=docker/dockerfile:1
# LiveBoard: 1 container = Vite build + Go relay (serve luôn web/dist ở cùng port).
# Cùng một image dùng cho Render (free web service) và Oracle VM (docker compose).
#
# Multi-arch: frontend và Go đều build trên $BUILDPLATFORM (kiến trúc của runner)
# rồi cross-compile sang $TARGETARCH. Nếu để buildx chạy npm/Go dưới QEMU thì
# image arm64 cho Oracle A1 mất gần một tiếng; cách này chỉ stage runtime là
# phải kéo base image của kiến trúc đích.

# ---------- 1. frontend ----------
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---------- 2. backend ----------
# modernc.org/sqlite là pure Go -> CGO_ENABLED=0, binary tĩnh, image nhỏ.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
ARG TARGETOS
ARG TARGETARCH
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w" -o /out/liveboard ./cmd/relay

# ---------- 3. runtime ----------
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 -h /app liveboard
COPY --from=build /out/liveboard /usr/local/bin/liveboard
COPY --from=web /src/web/dist /app/web/dist
COPY docker/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh \
    && mkdir -p /app/data \
    && chown -R liveboard:liveboard /app
WORKDIR /app
USER liveboard
ENV PORT=8080 \
    TZ=Asia/Ho_Chi_Minh \
    DB_PATH=/app/data/liveboard.db \
    EXCHANGE=auto \
    ONCHAIN=1 \
    MOCK=0
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=40s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${PORT}/api/health" >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
