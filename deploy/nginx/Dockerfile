# nginx with the media-service config template baked in (Swarm needs no bind mounts) and
# every Alpine package upgraded at build time (fixes released after the upstream image).
FROM docker.io/library/nginx:1.30.8-alpine
# CI passes the date as APK_REFRESH, so this layer is not taken from an old build cache.
ARG APK_REFRESH
RUN apk upgrade --no-cache
# The base nginx.conf also logs every request in the "combined" format, whose request line holds
# query strings (embed tokens) and /hls/ paths (link tokens). Our JSON formats (conf.d) leave both
# out, so the base access log goes.
RUN sed -i '/^[[:space:]]*access_log[[:space:]]/d' /etc/nginx/nginx.conf \
 && ! grep -q 'access_log' /etc/nginx/nginx.conf
COPY templates/ /etc/nginx/templates/
COPY 05-secret-from-file.envsh /docker-entrypoint.d/
ENV NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1
