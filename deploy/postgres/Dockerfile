# Official Postgres image with gosu removed. gosu is a Go binary that Trivy flags
# (CVE-2025-68121, Go stdlib crypto/tls — not reachable, gosu does no TLS); Alpine's su-exec (C)
# does the same privilege drop. The entrypoint is pointed at su-exec and gosu is deleted, so the
# image layer carries a whiteout and scanners no longer see the old binary.
FROM docker.io/library/postgres:18-alpine
RUN apk add --no-cache su-exec \
 && apk upgrade --no-cache libxml2 \
 && sed -i 's/\bgosu\b/su-exec/g' /usr/local/bin/docker-entrypoint.sh \
 && rm /usr/local/bin/gosu \
 && su-exec nobody true
