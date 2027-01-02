# COLT stability reports

Use **Test All Methods** for a quick check. Use **Generate Diagnostics** for a connection that starts well and later becomes slow or stops. For an existing connection on Android, **Package recent VPN history** preserves the [passive recording](live-diagnostics.md) while the VPN is running.

## Run a test

Import your existing VPN profile. Disconnect the VPN, keep the app open and select 5 or 10 minutes. The test only sends its own messages. It leaves device routes alone. It uses mobile data if mobile data is active. The app can save a partial report after the first completed check. If the OS kills the process before saving, the active test is lost.

On Linux, use `colt-client generate-diagnostics --profile client.colt --minutes 5`. The output directory defaults to `.colt-client/diagnostics`. Use a dedicated folder with `--output` to change it. Ctrl+C saves completed checks. Flags `--isp` and `--ping` are opt-in.

* Each v2 method has its own TCP or UDP checks, or both. A full base profile has 35 methods and 65 payload checks. An [enhanced 34-method enrollment](reliability.md) has up to 80 choices and 131 payload checks. The two [BALE Meet](bale.md) paths need separate local grants. An unpaired grant is marked as skipped. They share the observation window. A staggered start and 16 concurrent operations limit setup pressure.
* A client verifies fresh random data at the gateway about every 10 seconds, with a four-second deadline per check. Failed paths can reopen on a later check. Finishing the last checks may take several extra seconds. A slow network can reduce the sample count.
* A v0.0.28 or newer gateway supports persistent TCP verifier streams. Older gateways reply once and close. In this case COLT reports `single-echo` and reconnects about every 20 seconds. UDP uses a retained logical association. A protocol may internally rebuild its own transport.
* One TCP setup sends 4,096 test bytes. Subsequent stream checks send 512 bytes. UDP sends 96 bytes. For a ten-minute run on 80 choices, 61 full rounds with stream reuse exchange under 6 MB of test payload in both directions combined. Reconnecting on every round can raise this to about 40 MB. Protocol overhead, retries, handshakes and retransmissions add to the data charge. These checks measure responsiveness and continuity. They cannot establish bulk download speed or who caused a failure.
* A v1 WireGuard profile keeps one memory-only peer and runs its configured resolver checks. It has no echo verifier. Use `dns.json` for resolver results. No v1 byte totals are inferred.

## Read the ZIP

Open `summary.txt` first. The UTC filename uses the start time and a new random report ID. `summary.json` identifies configured methods, actual duration and partial runs. Compare this list with measured paths if you stopped early.

| File | What to look for |
| --- | --- |
| `methods.json` | Success and failure counts, reuse, time of first drop, estimated gaps and recoveries. Compare the early and late mean times and the 95th percentile. Setup time is included when a connection opens. |
| `timeline.jsonl`, `health-checks.json` | Each synthetic exchange, with method, protocol, sequence number, connection number, reuse, test bytes sent and received, stage and elapsed milliseconds. Offsets are relative to the test start. |
| `errors.jsonl` | Failed exchanges only. A timeout after a successful check is evidence of an interruption. The cause may be the device, access network, gateway or test load. |
| `traffic.json` | Cumulative payload bytes and message counts, plus approximate rates in each interval. These are application messages. A TCP write can span multiple packets. |
| `network.json`, `android-system.json` | Access type, MTU, DNS configuration counts and network changes where available. Android also samples operator, mobile network generation and device power restrictions where available. Missing fields mean unknown. |
| `connection.json` | Optional network ASN and matching provider, plus gateway reply times, TTLs and an estimated return hop count when possible. A hop estimate assumes an initial TTL. It does not identify routers. |
| `simulator-feedback.json`, `manifest.json` | The existing `colt-live/v1` projection and the active-test description. Give the complete ZIP to the simulator's private importer. Its live-report category may say passive. Refer to the manifest to identify an active run. |

There is no raw packet capture. Exact times, an operator and a network change together may still identify you. ZIPs are unencrypted. The optional lookup sends one request to ipwho.is, which sees your public IP. Optional pings go only to a numeric IPv4 gateway. Reports stay local until you share them. The 2 MB cap applies per stability ZIP and the newest three are retained. The Android cache can expire sooner under storage pressure. Deleting a ZIP leaves any separately saved copies and the rolling VPN journal intact.
