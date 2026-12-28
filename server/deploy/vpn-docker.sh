#!/bin/sh
set -eu

colt_image=${COLT_VPN_IMAGE:-colt:vpn}
colt_container=${COLT_VPN_CONTAINER:-colt-vpn-gateway}
colt_volume=${COLT_VPN_VOLUME:-colt-vpn-state}
colt_network=${COLT_VPN_NETWORK:-colt-vpn-net}
colt_bind=${COLT_VPN_BIND_IP:-127.0.0.1}
colt_port=${COLT_VPN_PORT:-51820}
colt_owner=org.irandigitalresistance.colt.role
colt_role=vpn

case "${1:---help}" in
    --help|-h)
        echo "Usage: vpn-docker.sh <init|enroll|revoke|start|stats> [options]"
        exit 0
        ;;
esac
colt_action=$1
shift

case "$colt_action" in
    init|enroll|revoke)
        exec docker run --rm --network none --read-only --cap-drop ALL \
            --security-opt no-new-privileges=true \
            --mount "type=volume,source=$colt_volume,target=/state" \
            "$colt_image" vpn "$colt_action" --state /state "$@"
        ;;
    start)
        if test "$#" -ne 0; then
            echo "Configure Docker options with the COLT_VPN environment variables." >&2
            exit 2
        fi

        if docker network inspect "$colt_network" >/dev/null 2>&1; then
            colt_network_role=$(docker network inspect \
                --format "{{ index .Labels \"$colt_owner\" }}" "$colt_network")
            if test "$colt_network_role" != "$colt_role"; then
                echo "Choose a network name reserved for COLT." >&2
                exit 1
            fi
        else
            docker network create --driver bridge --label "$colt_owner=$colt_role" "$colt_network" >/dev/null
        fi

        if test -n "${COLT_VPN_CPUS:-}"; then
            set -- --cpus "$COLT_VPN_CPUS"
        fi
        if test -n "${COLT_VPN_MEMORY:-}"; then
            set -- "$@" --memory "$COLT_VPN_MEMORY"
        fi
        exec docker run --detach --name "$colt_container" --restart unless-stopped \
            --label "$colt_owner=$colt_role" --network "$colt_network" \
            --read-only --cap-drop ALL --cap-add NET_ADMIN \
            --security-opt no-new-privileges=true \
            --sysctl net.ipv4.ip_forward=1 --sysctl net.ipv6.conf.all.forwarding=1 \
            --publish "$colt_bind:$colt_port:51820/udp" \
            --mount "type=volume,source=$colt_volume,target=/state" \
            --log-driver local --log-opt max-size=5m --log-opt max-file=2 \
            "$@" "$colt_image" vpn serve --state /state
        ;;
    stats)
        exec docker exec "$colt_container" colt-server stats --vpn --state /state "$@"
        ;;
    *)
        echo "Use init, enroll, revoke, start or stats." >&2
        exit 2
        ;;
esac
