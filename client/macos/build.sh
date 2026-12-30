#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
colt_build="$PWD/build/clients/macos"
colt_app="$colt_build/COLT.app"
colt_stage=$(mktemp -d)
trap 'rm -rf "$colt_stage"' EXIT

mkdir -p "$colt_app/Contents/MacOS"
cp client/macos/app/Info.plist "$colt_app/Contents/Info.plist"
for colt_arch in arm64 amd64; do
    case "$colt_arch" in
        arm64) colt_target=arm64 ;;
        amd64) colt_target=x86_64 ;;
    esac
    CGO_ENABLED=0 GOOS=darwin GOARCH=$colt_arch go build -tags with_gvisor,with_quic -trimpath -buildvcs=false \
        -o "$colt_stage/helper-$colt_arch" ./client/macos/helper
    xcrun swiftc -O -parse-as-library -target "$colt_target-apple-macosx13.0" \
        -module-name COLT client/macos/app/COLT.swift -o "$colt_stage/app-$colt_arch"
done
lipo -create "$colt_stage/helper-arm64" "$colt_stage/helper-amd64" -output "$colt_app/Contents/MacOS/colt-macos"
lipo -create "$colt_stage/app-arm64" "$colt_stage/app-amd64" -output "$colt_app/Contents/MacOS/COLT"
codesign --force --sign - --timestamp=none "$colt_app/Contents/MacOS/colt-macos" "$colt_app"
codesign --verify --deep --strict "$colt_app"
rm -f "$colt_build/COLT-macos.zip"
# Keep executable permissions without embedding local file metadata.
(cd "$colt_build" && COPYFILE_DISABLE=1 /usr/bin/zip -X -q -r COLT-macos.zip COLT.app)
printf '%s\n' "$colt_build/COLT-macos.zip"
