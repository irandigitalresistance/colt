#!/bin/sh
set -eu
cd "$(dirname "$0")"
colt_root=$(cd ../.. && pwd)
colt_output="$colt_root/build/clients/windows"
mkdir -p "$colt_root/.work" "$colt_output"
colt_stage=$(mktemp -d "$colt_root/.work/windows-build.XXXXXX")
trap 'rm -rf "$colt_stage"' EXIT
cp backend.go main.go diagnostics.go updates.go go.mod go.sum COLT.exe.manifest versioninfo.json "$colt_stage/"
cd "$colt_stage"
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0 \
    -platform-specific -manifest COLT.exe.manifest versioninfo.json
for colt_arch in amd64 arm64; do
    GOOS=windows GOARCH=$colt_arch CGO_ENABLED=0 go build -tags with_gvisor,with_quic -trimpath -buildvcs=false \
        -ldflags="-H=windowsgui -s -w" -o "$colt_output/COLT-Windows-$colt_arch.exe" .
    printf '%s\n' "$colt_output/COLT-Windows-$colt_arch.exe"
done
