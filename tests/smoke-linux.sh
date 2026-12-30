#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
colt_root=$(pwd)
colt_engine_arch=$(docker info --format '{{.Architecture}}')
case "$colt_engine_arch" in
    aarch64|arm64) colt_arch=arm64 ;;
    x86_64|amd64) colt_arch=amd64 ;;
    *) echo "Unsupported local Docker architecture" >&2; exit 1 ;;
esac
colt_arch=${COLT_TEST_ARCH:-$colt_arch}
for colt_image in debian:bookworm-slim ubuntu:24.04; do
    docker run --rm --platform "linux/$colt_arch" --network none --read-only --tmpfs /tmp:mode=0700,size=32m \
        --mount "type=bind,source=$colt_root/build/linux/$colt_arch,target=/colt,readonly" \
        "$colt_image" sh -ec '
            cd /tmp
            /colt/colt-server init --state server
            /colt/colt-server profiles --state server --out profiles --clients a,b
            /colt/colt-server serve --state server > server/console.log 2>&1 &
            colt_pid=$!
            trap "kill -TERM $colt_pid 2>/dev/null || true" EXIT
            i=0
            until test -s server/console.log; do
                i=$((i + 1))
                if test "$i" -gt 20; then exit 1; fi
                sleep 0.1
            done
            /colt/colt-client check --profile profiles/a.colt --state a --experiment smoke > checks.json
            /colt/colt-client test-all-methods --profile profiles/a.colt --state a --experiment smoke --output methods.json
            grep -q "\"passed\": 2" methods.json
            grep -q "\"skipped\": 1" methods.json
            if /colt/colt-client test-all-methods --profile profiles/a.colt --output profiles/a.colt 2>/dev/null; then
                echo "Refusing to overwrite the input profile failed" >&2
                exit 1
            fi
            /colt/colt-client run --profile profiles/a.colt --state a --experiment smoke \
                --id upload --direction upload --bytes 300001 --deadline 10s --output upload.json
            /colt/colt-server fault --state server --mode unavailable --method https-h1
            if /colt/colt-client test-all-methods --profile profiles/b.colt --state b --experiment smoke > partial.json 2>/dev/null; then
                echo "A failed listener should return a nonzero exit code" >&2
                exit 1
            fi
            grep -q "\"passed\": 1" partial.json
            grep -q "\"failed\": 1" partial.json
            grep -q "\"skipped\": 1" partial.json
            /colt/colt-client run --profile profiles/b.colt --state b --experiment smoke \
                --id download --direction download --bytes 300002 --deadline 10s --output download.json
            /colt/colt-client report --experiment smoke --output report.json \
                --log server/events --log a/events --log b/events
            /colt/colt-server logs --state server --experiment smoke --output server-events.jsonl
            /colt/colt-server archive --directory archive --experiment smoke --quota-mib 8 \
                --file report.json=report.json --file logs/server.jsonl=server-events.jsonl
            /colt/colt-server verify-archive --file archive/smoke.zip >/dev/null
            test "$(wc -c < server/files/a/smoke/upload/fixture.bin)" -eq 300001
            test "$(wc -c < b/files/b/smoke/download/fixture.bin)" -eq 300002
            grep -q "\"verified\": 2" report.json
            /colt/colt-client version
        '
    printf '%s smoke check passed\n' "$colt_image"
done
