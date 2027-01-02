# Testing and selecting VPN routes

One version 2 `.colt` file contains one client's credentials for every enabled route. The CLI, macOS, Windows and Android clients use the same Go registry and test engine. The file remains private. Enroll a separate client for simultaneous use on another device.

The [library review](library.md) covers 66 projects. Twenty-one entries map to implemented protocols or linked code. Multiple projects can use the same protocol. The other entries include DNS tools, content applications, control panels, external networks and additional runtimes. See [verification](verification.md) for what has run.

See [the upgrade guide](reliability.md) for optional ECH and SOCKS5 paths, existing enrollments and compatibility. The table below counts the base methods.

## Create a local experiment

Use the [tagged builds](../README.md#build-on-linux) or `./scripts/build.sh`. The following example uses a fresh directory, a loopback gateway and no external destinations. Run it in an isolated environment. Some protocol backends bind wildcard listeners even when clients dial a loopback address.

~~~sh
umask 077
mkdir -p var
colt-server vpn methods
colt-server vpn init --state var/multi --methods all --endpoint 127.0.0.1:48000
colt-server vpn enroll --state var/multi --client trial --output var/trial.colt
colt-server vpn serve --state var/multi
~~~

In another terminal, run the checks and inspect the server's view.

~~~sh
colt-client test-all-methods --profile var/trial.colt --output var/checks.json
colt-server stats --vpn --state var/multi --json
~~~

The example permits verification only. It cannot reach an application server. To test data forwarding, use the isolated lab below or initialize a **new state directory** with a reachable gateway IPv4 address, explicit destination networks in `--allow` and a reachable resolver in `--dns`. Include the resolver's address in the permitted networks if applications need DNS. Only use networks under your control. This build supports IPv4 destinations. It does not provide general IPv6 egress.

Use `--methods wireguard,openvpn-tcp,connect-udp` for a smaller ordered subset. Each enrollment consumes a block of consecutive listener ports starting at the configured base. An all-method enrollment reserves 35 slots per client. The BALE slot needs no open port. Some listeners use TCP, some use UDP, and Shadowsocks can use both. The enrollment command prints the allocated range. Keep it inside the private network. The original single-port Compose configuration is for version 1 only. Neither server mode opens a firewall or changes an existing gateway automatically.

The server watches enrollment and revocation while running. `colt-server vpn revoke --state var/multi --client trial` removes that client's listeners. The TLS certificate in a newly issued profile is valid for one year. Revoke and re-enroll before expiry. Treat every profile and the server state as secrets. A version 1 WireGuard file lacks the peer credentials and port assignments for these routes. A client cannot add them locally.

## What each result means

**Test All Methods** checks the routes in profile order even after a success or failure. Each check addresses its own engine directly. The automatic selector cannot answer on behalf of a failed route. The server maps a reserved test address and a distinct port per route to a verifier on loopback. Normal destination rules are applied separately.

| Route family | Number | What the client verifies |
| --- | ---: | --- |
| WireGuard and AmneziaWG Go | 2 | Two implementations in WireGuard-compatible mode with independent keys |
| OpenVPN | 2 | TCP and UDP outer sessions, each carrying both kinds of payload |
| OpenConnect | 1 | CSTP over TLS with direct session authentication |
| Shadowsocks | 2 | AEAD and 2022 suites |
| Hysteria, Hysteria 2 and TUIC | 3 | Separate QUIC sessions |
| VLESS, VMess and Trojan | 18 | Each over TLS, WebSocket, HTTP, gRPC, HTTP Upgrade and QUIC |
| HTTPS CONNECT, SSH | 2 | TCP streams. SSH allows only authorized forwarding |
| Naïve CONNECT | 2 | TCP streams over HTTP/2 or HTTP/3 using compatible record framing |
| MASQUE | 2 | CONNECT-UDP carries datagrams. CONNECT-IP carries both payloads |
| [BALE Meet](bale.md) | 1 | Authorized LiveKit data channel with a private grant on each participant |
| **Total** | **35** | **34 TCP checks and 31 UDP checks** |

A stream check exchanges 4,096 random bytes over a TLS connection to the verifier, authenticated against the profile certificate. A datagram check sends 96 random bytes and requires an exact reply. Each payload has a four-second deadline. A route passes when all its supported payloads succeed. The labels TCP and UDP refer to the **inner application traffic**. For example, OpenVPN over TCP can carry a UDP payload.

The report includes the route ID, elapsed time and per-payload outcome. A timeout alone cannot distinguish a configuration error, network filtering, packet loss or an offline gateway. Passing establishes a path to the verifier. Connectivity to a particular site, DNS resolution and performance require separate measurements.

## Automatic fallback

Import the file and choose **Connect VPN**. On Android these controls are in **Device VPN**. Disconnect before running a fresh diagnostic. On Linux, run `colt-client connect --profile var/trial.colt` with the permissions needed for a TUN device. For isolated application testing, adding `--local-port 19080` starts a loopback SOCKS5 listener instead. Other local processes can use that listener, so use a trusted single-user environment.

The client independently selects a stream route and a datagram route. Each checks its active route and the next eligible standby in parallel. A healthy standby stays selected. The search for another standby follows profile order and wraps at the end. Initial and recovery checks consider different protocol families. If both fail, the client tries up to four more candidates at a time. An unavailable payload type stays offline. A recovered route is eligible again without restarting the client. A working backup remains selected until it fails. There is no direct fallback in either selector. The external gateway address must remain reachable by the transport sockets.

An application may have to reconnect an existing stream after a switch. Automatic resumption from a saved byte offset belongs to COLT's separate transfer experiments. The VPN cannot preserve every third-party TCP connection across a route change. A full outage can take longer to classify because all alternatives must time out.

`colt-server stats --vpn --state var/multi --watch` shows routed TCP and UDP associations per client and method, separating checks from ordinary flows. The gateway replaces one snapshot every second. These counters measure connections and datagram associations. The simulator independently verifies actual replies.

## Repeat the local tests

~~~sh
go test -tags with_gvisor,with_quic ./...
./tests/multipath-linux.sh
./scripts/build.sh
python3 lab/methods.py --device --clients client-a-central \
  --project colt-device-review --prefix 10.227 --work .work/device-review
~~~

The Linux test needs local Docker, Go, and the simulator image `filtering-lab:colt` or an equivalent image with `ip` selected via `COLT_TEST_IMAGE`. It creates a disposable network namespace with no external network, brings up a dummy interface, checks TUN startup, and exchanges data with an independent test server. It repeats with IPv6 disabled.

The [simulator setup](experiments.md) is optional for normal operation. The final command creates a new 18-node experiment, verifies every route, drops only WireGuard, then tests live fallback, complete loss and restoration. Only the selected lab client receives the TUN device. On the default topology the device experiment reallocates 0.32 CPU cores and 80 MiB from the controller to the two endpoints while maintaining the combined limit. Omit `--device` to test via the loopback proxy. Use a fresh project name and work directory each time. The work directory contains credentials and recordings. Keep it private.

For a longer test, add `--walk` to a new device experiment. It keeps one client connected and blocks one additional listener at a time. At each step the client must select the first remaining route for each supported payload, retrieve the HTTPS fixture and receive an exact reply to a random UDP message. If either type runs out of eligible routes the corresponding request must fail. The runner checks the server's application counters for every supported combination and saves `route-walk.json` and `walk-counters.json`. This experiment replaces the single outage and restoration sequence. Its timings include Docker orchestration.

## Extending the registry

Add a stable ID and capability definition in [profile.go](../internal/multipath/profile.go). Append entries so existing verifier ports remain stable. Register the paired backends in [engine.go](../internal/multipath/engine.go) and construct the allowed settings in [routes.go](../internal/multipath/routes.go). Keep raw engine configuration, executables and server private keys out of client profiles. Add a mapping or reason to [the review](../lab/library_review.py) and run `python3 lab/catalog.py` with both source checkouts present. The catalog test rejects unknown routes and unreviewed library entries.

COLT links [sing-box](https://github.com/SagerNet/sing-box), [AmneziaWG Go](https://github.com/amnezia-vpn/amneziawg-go), [masque-go](https://github.com/quic-go/masque-go) and [connect-ip-go](https://github.com/quic-go/connect-ip-go). Versions and other dependencies are pinned in [go.mod](../go.mod). Review the upstream licenses and distribution requirements before publishing binaries.
