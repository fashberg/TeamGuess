FROM node:25-alpine AS deps
WORKDIR /app
RUN npm install -g pnpm@9.15.9 --no-audit --no-fund
COPY package.json pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

FROM node:25-alpine AS build
WORKDIR /app
RUN npm install -g pnpm@9.15.9 --no-audit --no-fund
COPY --from=deps /app/node_modules ./node_modules
COPY . .
# The API upstream is NOT baked in: src/middleware.ts reads API_URL at request time (see the runtime stage)
ARG BUILD_ID=dev
ARG BUILD_DATE=
ENV NEXT_TELEMETRY_DISABLED=1 NEXT_PUBLIC_BUILD_ID=$BUILD_ID NEXT_PUBLIC_BUILD_DATE=$BUILD_DATE
RUN pnpm build

FROM node:25-alpine
# Pick up Alpine security fixes on every (scheduled) rebuild, not only when the base image is republished
RUN apk upgrade --no-cache
WORKDIR /app
ARG BUILD_ID=dev
# HOSTNAME=:: → Node listens on IPv6 and IPv4 (dual-stack clusters probe pods over IPv6)
# API_URL: Go API upstream for the same-origin /api proxy, read at runtime – override per deployment
# (docker compose: http://api:8080, Helm: the release's API service).
ENV NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 PORT=1337 HOSTNAME=:: BUILD_ID=$BUILD_ID API_URL=http://teamguess-api:8080
# BASE_DOMAIN (subdomain mode, e.g. teamguess.example.com) is read at runtime by the middleware – set it on the
# container, empty = single mode
COPY --from=build --chown=node:node /app/.next/standalone ./
COPY --from=build --chown=node:node /app/.next/static ./.next/static
COPY --from=build --chown=node:node /app/public ./public
USER node
EXPOSE 1337
CMD ["node", "server.js"]
