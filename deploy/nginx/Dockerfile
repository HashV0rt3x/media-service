# nginx with the media-service config template baked in (Swarm needs no bind mounts) and
# libxml2 upgraded past HIGH CVEs present in the upstream image at build time.
FROM docker.io/library/nginx:1.30.8-alpine
RUN apk upgrade --no-cache libxml2
COPY templates/ /etc/nginx/templates/
COPY 05-secret-from-file.envsh /docker-entrypoint.d/
ENV NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1
