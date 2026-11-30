# Loki's image has no shell or HTTP client, so a static busybox is added for the compose
# healthcheck (busybox wget against /ready). Both base images are multi-arch.
FROM docker.io/library/busybox:1.37-musl AS busybox
FROM docker.io/grafana/loki:3.6.23
COPY --from=busybox /bin/busybox /usr/local/bin/busybox
