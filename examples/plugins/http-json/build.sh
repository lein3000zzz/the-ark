#!/bin/sh
# Builds the plugin and packs it into a bundle to install under Settings, Plugins:
#   examples/plugins/http-json/build.sh [directory for the bundle]
# GOOS and GOARCH choose the system that The Ark runs on. The images are for linux.
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH= cd -- "$here/../../.." && pwd)
out=${1:-$root/dist}
os=${GOOS:-linux}
arch=${GOARCH:-$(go env GOARCH)}

mkdir -p "$out"
out=$(CDPATH= cd -- "$out" && pwd)
binary=$(mktemp)
trap 'rm -f "$binary"' EXIT

cd "$root"
CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags '-s -w' -o "$binary" ./examples/plugins/http-json
GOOS= GOARCH= go run ./pkg/pluginsdk/cmd/ark-plugin-pack \
	-manifest "$here/ark-plugin.json" -binary "$binary" -out "$out/http-json_${os}_${arch}.tar.gz"

echo "$out/http-json_${os}_${arch}.tar.gz"
