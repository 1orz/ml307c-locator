# Frontend build (Vite/React) served by Caddy, which also proxies the backend.
FROM node:26-alpine AS build
WORKDIR /app
# Node 26 no longer bundles corepack; install pnpm directly (match the lockfile major).
RUN npm install -g pnpm@11
COPY package.json pnpm-lock.yaml* pnpm-workspace.yaml ./
RUN pnpm install --no-frozen-lockfile
COPY . .
# Build-time public config (env files are excluded from the build context).
ARG VITE_AMAP_KEY=
ARG VITE_TIANDITU_KEY=
RUN pnpm build

FROM caddy:2.11-alpine
COPY Caddyfile /etc/caddy/Caddyfile
COPY --from=build /app/dist /srv
