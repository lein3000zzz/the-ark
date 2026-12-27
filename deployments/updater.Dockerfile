# syntax=docker/dockerfile:1

# The updater, which replaces the other containers when the API asks. Build from the repository
# root:
#   docker build -f deployments/updater.Dockerfile -t the-ark-updater .
# Go compiles for the image's platform on the builder's own, so arm64 needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build

ARG TARGETOS TARGETARCH

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd ./cmd
COPY internal ./internal

ARG VERSION=dev
ARG COMMIT=
ARG BUILD_DATE=

RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -o /out/ark-updater \
      -ldflags="-s -w \
        -X github.com/lein3000zzz/the-ark/internal/buildinfo.Version=${VERSION} \
        -X github.com/lein3000zzz/the-ark/internal/buildinfo.Commit=${COMMIT} \
        -X github.com/lein3000zzz/the-ark/internal/buildinfo.BuildDate=${BUILD_DATE}" \
      ./cmd/ark-updater

# The docker command with Compose. It runs as root, which the Docker socket asks for anyway.
FROM docker:29-cli

COPY --from=build /out/ark-updater /usr/local/bin/ark-updater

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/ark-updater"]
CMD ["serve"]
