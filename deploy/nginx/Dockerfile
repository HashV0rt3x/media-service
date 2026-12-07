# nginx with the media-service config template baked in (Swarm needs no bind mounts) and
# every Alpine package upgraded at build time (fixes released after the upstream image).
FROM docker.io/library/nginx:1.30.8-alpine
RUN apk upgrade --no-cache
COPY templates/ /etc/nginx/templates/
COPY 05-secret-from-file.envsh /docker-entrypoint.d/
ENV NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1
