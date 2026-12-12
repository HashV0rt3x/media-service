# syntax=docker/dockerfile:1
# Multi-arch (amd64 + arm64) build. Go cross-compiles on the build platform; only the
# small runtime stages run on the target architecture.

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.24 AS build
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web
# /docs: the generated page and its handler only (the generator inputs stay out of the image)
COPY docs-site/site.go docs-site/integration.html ./docs-site/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

# ---------------------------------------------------------------------------
FROM alpine:3.24 AS api
# apk upgrade: security fixes released after the base image was built (Trivy gate in CI).
# CI passes the date as APK_REFRESH: a new value makes the build cache miss here, so the
# packages are fetched again at least once a day instead of coming from an old cached layer.
ARG APK_REFRESH
RUN apk upgrade --no-cache \
 && apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 app && adduser -S -D -H -u 10001 -G app app \
 && mkdir -p /data/media && chown app:app /data/media
COPY --from=build /out/api /out/mediactl /usr/local/bin/
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/api"]

# ---------------------------------------------------------------------------
FROM alpine:3.24 AS worker
# ffmpeg runs as the unprivileged "app" user; CPU/memory limits come from the
# orchestrator (compose / Swarm deploy.resources). APK_REFRESH: see the api stage.
ARG APK_REFRESH
RUN apk upgrade --no-cache \
 && apk add --no-cache ca-certificates tzdata ffmpeg \
 && addgroup -S -g 10001 app && adduser -S -D -H -u 10001 -G app app \
 && mkdir -p /data/media /work && chown app:app /data/media /work
COPY --from=build /out/worker /out/mediactl /usr/local/bin/
USER 10001:10001
ENV WORK_DIR=/work
EXPOSE 9090
ENTRYPOINT ["/usr/local/bin/worker"]
