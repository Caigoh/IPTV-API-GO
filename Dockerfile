# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-arm64} \
    go build -trimpath -ldflags="-s -w" -o /out/iptv-go ./cmd/iptv-go

# 纯 Go 静态二进制：运行时只有本程序，不含 Python / Node / ffmpeg。
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && rm -rf /var/cache/apk/*
COPY --from=build /out/iptv-go /usr/local/bin/iptv-go
ENV APP_WORKDIR=/iptv-go \
    PORT=8080 \
    TZ=Asia/Shanghai \
    CCTV_CACHE_MB=32
WORKDIR /iptv-go
RUN mkdir -p /iptv-go/config /iptv-go/output
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/iptv-go"]
