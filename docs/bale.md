# BALE Meet in COLT

`bale` is the 35th VPN method. It carries TCP streams and individually framed UDP datagrams through a private meeting's reliable data channel. Both participants need permission to send application data. UDP over this ordered channel can slow down when a packet is lost.

**What has been verified**  The Go client and gateway have exchanged real traffic through a local LiveKit server. The Android emulator, CLI and macOS helper have run the same checks. Live BALE availability, permission for relaying, and compatibility with the archived Nova application remain unverified. This adapter starts at the point where an authorized meeting already provides a LiveKit URL and participant tokens. It cannot turn a BALE login, meeting invitation, bot token or Nova `wtc1:` value into a room grant.

## Keep your existing profile

* A v1 WireGuard profile continues to use WireGuard.
* A previous full v2 profile keeps all 34 original routes. Pairing both ends with their own grants adds BALE in memory. The file stays unchanged. Each end derives a separate credential using HKDF-SHA256 with the enrollment certificate and existing shared key.
* New `--methods all` enrollments include a dedicated BALE credential in slot 35. Keep the original file for clients that predate this change. Older apps reject unknown route IDs.
* A custom subset needs an explicit `bale` entry. The order of the entries is the selection priority. BALE opens no gateway listener.

## Pair an authorized room

Use two distinct, short-lived, room-scoped participant grants for one enrollment, one on the gateway and the other on the device. Use a separate pair per concurrent device. Never put an account password, OTP, room service API secret or reusable account session into COLT. The room service authenticates tokens. The local check rejects expired tokens, grants with more than 24 hours remaining, tokens that explicitly disable data and several administrative grants.

Save each grant privately as a separate JSON document with the `.colt` extension. This client example shows the field names. The example values cannot establish a connection.

~~~json
{
  "kind": "colt-bale",
  "version": 1,
  "label": "trial",
  "role": "client",
  "url": "wss://meeting.example.invalid",
  "token": "<short-lived client participant JWT>",
  "peer": "<server participant identity>"
}
~~~

For the gateway copy set `role` to `server`, use the gateway participant's own token and set `peer` to the client's participant identity. Both labels must match the existing COLT enrollment. Use a trusted endpoint. A grant authorizes joining that room when a test or VPN starts. The provider can see meeting participation, connection details, traffic sizes and timing. Use the provider's [room permissions](https://docs.livekit.io/frontends/reference/tokens-grants/) and [data channel](https://docs.livekit.io/transport/data/packets/) only with permission. COLT publishes no microphone or camera tracks.

### Gateway

For the existing `trial` enrollment, install only its server grant and start the gateway.

~~~sh
colt-server vpn pair-bale --state var/multi --client trial --grant private/server.colt
colt-server vpn serve --state var/multi
~~~

The private copy is stored under `var/multi/bale/trial.colt`. Changes take effect when the gateway next starts. To remove the grant run `colt-server vpn unpair-bale --state var/multi --client trial` and restart the gateway. Revoking the enrollment also removes its saved grant. End or revoke the meeting separately at the provider when needed.

### Device

* **Android**  Open **Device VPN**, import your ordinary VPN profile, then use **Import VPN profile or BALE grant** again to select the client grant.
* **Windows and macOS**  Use **Import profile** twice in the same order. Look for **BALE paired**.
* **CLI**  Pass `--bale-grant` alongside `--profile` to `test-all-methods`, `generate-diagnostics` or `connect`.

~~~sh
colt-client test-all-methods --profile private/trial.colt --bale-grant private/client.colt
colt-client generate-diagnostics --profile private/trial.colt --bale-grant private/client.colt --minutes 5
~~~

Disconnect before replacing a grant. Reimporting the original VPN profile clears the device's saved grant. On the CLI omit the flag to use the original profile alone. Keep both files out of shared diagnostics. Remove downloaded copies after importing if they are no longer needed.

## Read the results

The meeting must pass a readiness exchange, certificate-pinned TLS, enrollment authentication and separate round-trip checks. The gateway applies its existing destination allowlist to each flow. With an empty allowlist only diagnostic traffic can pass.

| Result | Meaning |
| --- | --- |
| `meeting-required`, `meeting-invalid` | A matching private grant is missing or unreadable. |
| `meeting-expired`, `data-disabled` | Renew the grant or check data permissions. |
| `meeting-unavailable`, `peer-unavailable` | Joining the room or reaching the other participant failed. |
| `gateway-auth` | The authenticated COLT exchange failed. Check that the two sides belong to the same enrollment. |
| `TCP verified`, `UDP verified` | The corresponding test payload reached the gateway verifier and returned intact. |

**Test All Methods** probes each method directly. **Generate Diagnostics** measures reuse, delays, interruptions, recovery and payload byte counts. The gateway's `methods-stats.json` records the BALE session state, probe counts and flow counts separately. A configured grant and a successful room join alone cannot make a method pass.

During a VPN connection the selectors verify TCP and UDP independently. A failed active method causes the selector to try another verified method. If none are available COLT blocks that traffic. Existing application sockets may need to reconnect. The room and its ICE servers must be reachable over the underlying network. Full-device routing to a remote meeting and network handovers require separate on-device validation.

## Reproduce the local tests

Use a disposable machine or network namespace with external egress blocked. A local [LiveKit development server](https://docs.livekit.io/transport/self-hosting/local/) must be running on the loopback address. The test helper accepts only a port and supplies short-lived development tokens for randomly named rooms. The development credentials are public and belong only on an isolated machine. Configure local STUN or block outbound STUN in the test environment.

~~~yaml
port: 17880
bind_addresses: ["127.0.0.1"]
rtc:
  node_ip: "127.0.0.1"
  use_external_ip: false
  enable_loopback_candidate: true
  stun_servers: ["127.0.0.1:17882"]
  udp_port: 17882
  tcp_port: 17881
  ips:
    includes: ["127.0.0.1/32"]
~~~

Save the YAML as `room.yaml` in a private test directory. Start `livekit-server --config room.yaml --dev` there. From the COLT root in a second terminal run the following commands.

~~~sh
export COLT_LIVEKIT_TEST_PORT=17880
go test -count=1 -tags with_gvisor,with_quic ./internal/multipath -run 'TestBale|TestRoundtrip'
mkdir -p .work
COLT_SOAK_RESULTS="$(mktemp -d .work/meet.XXXXXX)/samples.jsonl" \
  go test -timeout 12m -count=1 -tags with_gvisor,with_quic ./internal/multipath -run '^TestStabilityAllConfigured$'
~~~

The ordinary offline suite keeps the original 34-method matrix and tests the unpaired state. The room-enabled suite adds the two BALE paths, verifies forwarding to permitted loopback targets, interrupts the meeting and checks fallback and complete outage handling.
