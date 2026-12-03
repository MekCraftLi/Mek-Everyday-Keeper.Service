# Multi-stage lightweight container for Mek-Everyday-Keeper Service
FROM golang:1.26-alpine AS builder
WORKDIR /src
ENV GOPROXY=https://goproxy.cn,direct
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/keeper-server ./cmd/keeper-server \
 && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/keeper ./cmd/keeper \
 && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/cattr-migrate ./cmd/cattr-migrate

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata zstd ffmpeg openssh-client \
 && adduser -D -u 1000 keeper \
 && mkdir -p /data/assets /data/cold /data/energy \
 && chown -R 1000:1000 /data

COPY --from=builder /out/keeper-server /usr/local/bin/keeper-server
COPY --from=builder /out/keeper /usr/local/bin/keeper
COPY --from=builder /out/cattr-migrate /usr/local/bin/cattr-migrate

USER 1000:1000
WORKDIR /data
ENV KEEPER_LISTEN="0.0.0.0:8780" \
    KEEPER_DATA_DIR="/data"

EXPOSE 8780
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD keeper --url http://127.0.0.1:8780 status --json >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/keeper-server"]
