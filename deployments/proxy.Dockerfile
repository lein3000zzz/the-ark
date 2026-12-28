# syntax=docker/dockerfile:1

# Caddy with the site's configuration. Build from the repository root:
#   docker build -f deployments/proxy.Dockerfile -t the-ark-proxy .
FROM caddy:2-alpine

COPY web/Caddyfile /etc/caddy/Caddyfile

EXPOSE 80 443
