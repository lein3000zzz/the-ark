# syntax=docker/dockerfile:1

# The web app, rendered on the server. Build from the repository root:
#   docker build -f deployments/web.Dockerfile -t the-ark-web .
# The build runs on the builder's own platform. What it leaves is JavaScript alone, which
# the image of any platform can run.
FROM --platform=$BUILDPLATFORM node:22-alpine AS build

WORKDIR /src

COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund

COPY web ./
RUN npm run build && npm prune --omit=dev --no-audit --no-fund

FROM node:22-alpine

WORKDIR /app

ENV NODE_ENV=production \
    HOST=0.0.0.0 \
    PORT=3000

COPY --from=build /src/package.json ./
COPY --from=build /src/node_modules ./node_modules
COPY --from=build /src/build ./build

USER node

EXPOSE 3000
CMD ["node", "node_modules/@react-router/serve/bin.js", "./build/server/index.js"]
