#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
colt_root=$(pwd)
colt_mobile_version=v0.0.0-20261210021432-8278c22f72ca
colt_android_api=26
colt_ndk_version=28.2.13676358
colt_android_task=:app:assembleDebug
if test "${1:-}" = --release; then
    colt_android_task=:app:assembleRelease
    shift
fi
if test -z "${ANDROID_HOME:-}"; then
    if test -d "$HOME/Library/Android/sdk"; then
        ANDROID_HOME="$HOME/Library/Android/sdk"
    else
        ANDROID_HOME="$HOME/Android/Sdk"
    fi
fi
export ANDROID_HOME
export ANDROID_NDK_HOME="${ANDROID_NDK_HOME:-$ANDROID_HOME/ndk/$colt_ndk_version}"
test -f "$ANDROID_NDK_HOME/source.properties" || {
    echo "Install Android NDK $colt_ndk_version or set ANDROID_NDK_HOME." >&2
    exit 1
}
colt_mobile_bin="$colt_root/.work/android-tools/$colt_mobile_version"
mkdir -p "$colt_mobile_bin" "$colt_root/client/android/app/libs"
if ! test -x "$colt_mobile_bin/gomobile" || ! test -x "$colt_mobile_bin/gobind"; then
    GOBIN="$colt_mobile_bin" go install \
        "golang.org/x/mobile/cmd/gomobile@$colt_mobile_version" \
        "golang.org/x/mobile/cmd/gobind@$colt_mobile_version"
fi
export PATH="$colt_mobile_bin:$PATH"
# Gomobile records absolute module replacements in the native build metadata.
colt_bind_src=$(mktemp -d /tmp/colt-android-src.XXXXXX)
trap 'rm -rf "$colt_bind_src"' EXIT
mkdir -p "$colt_bind_src/client/android"
cp "$colt_root/go.mod" "$colt_root/go.sum" "$colt_bind_src/"
cp -R "$colt_root/internal" "$colt_root/methods" "$colt_bind_src/"
cp -R "$colt_root/client/android/bridge" "$colt_bind_src/client/android/"
cd "$colt_bind_src/client/android/bridge"
go test -tags with_gvisor,with_quic ./...
gomobile bind -tags with_gvisor,with_quic -trimpath -ldflags "-s -w" \
    -target android/arm64,android/amd64 -androidapi "$colt_android_api" \
    -javapkg org.irandigitalresistance.colt -o "$colt_root/client/android/app/libs/colt.aar" .
cd "$colt_root/client/android"
./gradlew --no-daemon "$colt_android_task" "$@"
