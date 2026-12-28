# syntax=docker/dockerfile:1

# The API server. Build from the repository root:
#   docker build -f deployments/api.Dockerfile -t the-ark-api .
# Go compiles for the image's platform on the builder's own, so arm64 needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build

ARG TARGETOS TARGETARCH

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg

ARG VERSION=dev
ARG COMMIT=
ARG BUILD_DATE=

RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -o /out/ark \
      -ldflags="-s -w \
        -X github.com/lein3000zzz/the-ark/internal/buildinfo.Version=${VERSION} \
        -X github.com/lein3000zzz/the-ark/internal/buildinfo.Commit=${COMMIT} \
        -X github.com/lein3000zzz/the-ark/internal/buildinfo.BuildDate=${BUILD_DATE}" \
      ./cmd/ark

# Where external plugins go. A new volume takes over the directory with its owner.
RUN mkdir -p /out/plugins

# Nothing but CA certificates, time zones and a user that is not root.
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/ark /ark
COPY --from=build --chown=65532:65532 --chmod=750 /out/plugins /var/lib/ark/plugins

EXPOSE 8080
ENTRYPOINT ["/ark"]
CMD ["serve"]
