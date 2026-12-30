#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
colt_root=$(pwd)
colt_image=golang:1.26-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0
colt_host=$(uname -sm)
case "$colt_host" in
    "Darwin arm64") colt_host_target=darwin/arm64 ;;
    "Darwin x86_64") colt_host_target=darwin/amd64 ;;
    "Linux aarch64") colt_host_target=linux/arm64 ;;
    "Linux x86_64") colt_host_target=linux/amd64 ;;
    *) echo "Unsupported local architecture" >&2; exit 1 ;;
esac
mkdir -p "$colt_root/.work/gocache" "$colt_root/.work/gomodcache" "$colt_root/build"
docker run --rm --user "$(id -u):$(id -g)" -e GOMODCACHE=/modules -e GOCACHE=/cache \
    -v "$colt_root/.work/gomodcache:/modules" -v "$colt_root/.work/gocache:/cache" \
    -v "$colt_root:/src:ro" -w /src "$colt_image" \
    sh -ec '
        # Fetch only modules used by these targets. Optional native bindings
        # for unrelated platforms can be substantially larger than COLT.
        go list -deps -test -tags with_gvisor,with_quic ./... >/dev/null
        for target in linux/arm64 linux/amd64 "$@"; do
            GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 \
                go list -deps -tags with_gvisor,with_quic ./client/cli ./server/cli >/dev/null
        done' colt-deps "$colt_host_target"
docker run --rm --network none --user "$(id -u):$(id -g)" -e GOCACHE=/cache \
    -e GOMODCACHE=/modules -v "$colt_root/.work/gomodcache:/modules:ro" \
    -v "$colt_root:/src" -v "$colt_root/.work/gocache:/cache" -w /src "$colt_image" \
    sh -ec '
        go vet -tags with_gvisor,with_quic ./...
        go test -tags with_gvisor,with_quic ./...
        for target in linux/arm64 linux/amd64 "$@"; do
            mkdir -p "build/$target"
            goos=$(printf "%s" "$target" | cut -d / -f 1)
            goarch=$(printf "%s" "$target" | cut -d / -f 2)
            for role in client server; do
                CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
                    go build -tags with_gvisor,with_quic -trimpath -buildvcs=false -ldflags="-s -w" -o "build/$target/colt-$role" "./$role/cli"
            done
        done' colt-build "$colt_host_target"
