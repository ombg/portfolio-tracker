# Build context is services/web. Two images: the default (last) stage serves plain HTTP for localhost; target `lan`
# serves HTTPS on the LAN with a Route 53 DNS-01 certificate (D-45, docker-compose.lan.yml).
FROM node:22.12.0-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --ignore-scripts
COPY . .
RUN npm run build

# Caddy with the Route 53 DNS provider, for the DNS-01 challenge. Built only for target `lan`.
FROM caddy:2.11.9-builder-alpine AS caddy-route53
RUN xcaddy build --with github.com/caddy-dns/route53@v1.6.3

FROM caddy:2.11.9-alpine AS lan
COPY --from=caddy-route53 /usr/bin/caddy /usr/bin/caddy
COPY Caddyfile.lan /etc/caddy/Caddyfile
COPY site.caddy /etc/caddy/site.caddy
COPY --from=build /app/dist /srv

FROM caddy:2.11.9-alpine AS local
COPY Caddyfile /etc/caddy/Caddyfile
COPY site.caddy /etc/caddy/site.caddy
COPY --from=build /app/dist /srv
