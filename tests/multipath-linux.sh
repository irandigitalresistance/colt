#!/bin/sh
# Exercise real data forwarding in a disposable network namespace.
set -eu
cd "$(dirname "$0")/.."
case "$(docker info --format '{{.Architecture}}')" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "Unsupported local Docker architecture" >&2; exit 1 ;;
esac
mkdir -p .work
work=$(mktemp -d "$PWD/.work/routing-test.XXXXXXXX")
trap 'rm -f "$work/test"; rmdir "$work"' EXIT
GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go test -c -trimpath \
    -tags with_gvisor,with_quic ./internal/multipath -o "$work/test"
for disabled in 0 1; do
    docker run --rm --network none --read-only --device=/dev/net/tun --cap-add=NET_ADMIN \
        --sysctl "net.ipv6.conf.all.disable_ipv6=$disabled" \
        --mount "type=bind,source=$work/test,target=/opt/colt-test,readonly" \
        --entrypoint sh "${COLT_TEST_IMAGE:-filtering-lab:colt}" -ec '
            ip link add data type dummy
            ip addr add 10.221.9.4/24 dev data
            ip link set data up
            ip route add default via 10.221.9.1
            COLT_ISOLATED_TUN=1 /opt/colt-test -test.run=TestIsolated -test.v -test.timeout=90s'
done
