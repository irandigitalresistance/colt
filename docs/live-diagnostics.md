# Live VPN diagnostics for Android

## Inspection before implementation

* Device VPN reads a two-second heartbeat and selected methods from a separate service process. A method name can remain valid when internet access fails. The WireGuard backend has separate counters and handshake times.
* The multipath monitor already tests both transports, but discards the check error. The server has a traffic tracker. Neither the transfer log nor the disconnected Test All Methods report provides an incident timeline for device VPN traffic.
* Android has three processes. The VPN UI must not load a second Go runtime or touch service state to export. The existing network report has bounded operator metadata and explicitly requested external checks.
* The simulator currently accepts a single small report.json and excludes COLT observations from calibration. Live reports need a separate bounded import path, with no simulator dependency in COLT.

## Implementation and verification plan

1. Attach a read-only observer to the existing Go monitor and routed connections. Measure the existing checks, selections, byte deltas and DNS response headers. Test direction, response codes, timeouts and observer isolation. Preserve routing, timers and profile formats.
2. Add a versioned event allowlist and process-safe, time- and size-bounded journal. Test invalid data, partial writes, clock changes, restart, retention and saturation. Keep diagnostics off VPN threads.
3. Observe Android lifecycle, underlying link callbacks, VPN validation, foreground state and power and memory signals. Cover legacy WireGuard to the extent its backend permits. Show separate reachability signals and mark unknowns.
4. Correlate interruptions, successful checks, unanswered traffic, method changes and recovery. Flag evidence separately from suggested causes. Build offline ZIPs from a read-only snapshot with typed summaries, timelines and a minimal private review projection.
5. Put export on Device VPN and the home screen. Exercise the native chooser, read-only sharing and document save during an active session and offline. Preserve all existing controls.
6. Extend the simulator private importer with strict bounds and validation, keep the old formats working and show live evidence in review. Test rejection of unsafe archives, no automatic calibration and review rendering.
7. Run local Go, Android and simulator regressions. Use a disposable Android emulator, a local gateway and fictional traffic to exercise normal connectivity and controlled faults. Inspect exports created through the UI. Sign and verify a versioned release APK against the previous signing identity, provide a sample and record exact test coverage and limitations in English and Persian.

## Using the report

When your internet stops working, keep COLT connected, open COLT, press Export VPN Diagnostics, and share the generated file with me.

The same button is on the home screen and Device VPN. Android opens its sharing menu. If offline, closing the menu leaves **Save ZIP** available for a local copy. No report is sent automatically. Activity times and an operator can still identify a participant when combined with other knowledge. Only give a report to a trusted reviewer. A saved or shared copy is outside COLT's deletion policy.

## What the recording can establish

The service, the default VPN, gateway checks, DNS answers and internet access are separate signals. A working gateway can coexist with failing DNS or a silent destination. Android may mark the VPN validated during an outage. COLT reports that as Android's assessment. It makes no independent request to a public website. During sustained outgoing traffic with no incoming data for about 12 seconds the screen warns of a possible stall. Ordinary silence for 30 seconds counts as inactivity. A one-way upload, control traffic or unrelated incoming data can mislead these heuristics.

The multipath engine observes its existing TCP and UDP challenge checks, including candidate and recovery checks. Their duration includes transport setup when needed. A check failure fraction is **not a packet-loss estimate**. A route recovery measures the time between the observed failure and a verified selection or resumed check. Gateway recovery does not prove that an app has recovered. All client methods and timeouts remain unchanged.

On Android the byte counters sit at the gVisor TUN boundary, including the fast forwarding path. They count interface bytes including headers, retransmissions and control packets, not billable bytes. Outgoing and incoming data counts exclude control-only TCP segments. Some bytes offered to the interface can fail to reach an app. DNS analysis correlates only fixed UDP/53 header fields using a short-lived in-memory port and transaction ID. An answer means a successful code with a nonzero answer count. No name or message is copied to storage. Matching is capped at 256 requests, with a five-second minimum timeout evaluated on the next four-second sample. Fragments, extension headers, TCP DNS, encrypted DNS, cached answers and some split buffers are invisible. A late reply can look like a timeout. Legacy version 1 WireGuard exposes peer totals and recent handshake evidence only. Its statistics are sampled every five seconds while the backend is up.

There is no background ISP lookup or ping. A separate disconnected **Test All Methods** network report offers a disclosed lookup and three gateway pings. **Copy measurements to VPN diagnostics** explicitly adds only the optional measurements, timestamped when copied. They may describe a different link. The return-hop estimate assumes an initial TTL of 64, 128 or 255 and requires consistent replies. An ignored ping does not prove packet loss. Operator and PLMN are Android observations where accessible. A known operator name or ASN match comes from the bundled catalog. Missing information remains unknown. No phone, location or storage permission is required.

## Storage and privacy

* Process-local queues accept at most 512 pending writes. The Go observer uses a separate 256-event queue. Saturation drops observations and records a gap when possible. Abrupt termination may lose the last queued records or the current aggregation window.
* The private journal uses locked, append-only segments of at most 64 KiB, rotated at least once per active minute. Reads disregard incomplete tails, out-of-window entries and any record failing the event allowlist. Time pruning on access uses the most recent 30 minutes. Inactive files can remain on disk until the next cleanup. The home screen **Log limit** defaults to 50 decimal MB, with three quarters for journal data and one quarter for private share copies. Transfers have their own allowance. Android may evict cached copies sooner. Old share files expire on cleanup after 30 minutes.
* A snapshot takes up to 2,000,000 bytes of recent journal segments and 8,000 events. The share ZIP is capped at the smaller of 4,000,000 bytes and a quarter of the limit. The export shortens the oldest end first and marks truncation. Storage pressure can replace history before 30 minutes. A user-selected saved copy is independent of the cache.
* No addresses, profile labels, secrets, SSIDs, hardware or subscriber identifiers, coordinates, DNS names, payloads, other app logs or system log dumps enter the schema. ZIPs contain sensitive metadata in plain text. A read-only URI grant lets the chosen receiving app read the file.

## Machine format `colt-live/v1`

All times ending in `_ms` are integer milliseconds. `utc_ms`, `occurred_ms`, `generated_utc_ms`, `retained_from_ms` and last event timestamps use Unix UTC. `mono_ms` is Android elapsed realtime including sleep. Compare monotonic times only within one boot. A zero last-reply timestamp or profile number means no evidence. Omitted values are unavailable. A missing event cannot establish success. All JSON objects at file root carry `schema`. JSONL files contain one event per line with `v=1`, `kind`, `utc_ms` and `mono_ms`. Event names and descriptive fields use restricted values. The code defines the allowlist in `LiveSchema.java`. Archive readers should ignore unknown future versions rather than guess.

| Entry | Contents |
| --- | --- |
| `manifest.json` | Random per-export report ID, app version, generation time, event count, interpretation and truncation |
| `summary.txt` and `summary.json` | Human explanation and equivalent machine evidence including the last observed states, totals across retained sessions, counters for the latest session, missing observations and up to 80 recent findings. Findings include observation time, code, observed or suspected certainty, detail, selected methods and duration when available. Recurring identical findings are limited to one per ten seconds. |
| `timeline.jsonl` and `errors.jsonl` | All retained events in recording order by UTC and a subset of error or interruption signals. A failed candidate is not an active failure. |
| `connection.json` | Service state, foreground status, numeric VPN profile version, interface MTU and Android default VPN validation. |
| `network.json` | Network, link callbacks and optional samples. Includes transport, handover, operator, PLMN, radio generation, metering, roaming, route availability, validation, captive, proxy, DNS server counts, private DNS state and estimated link speeds in kbit/s where reported. Optional echoes are replies out of three. |
| `methods.json` | Per-protocol previous and new method, initial choice, failed active check, no healthy route, recovery, periodic snapshot or legacy selection. |
| `health-checks.json` | Protocol, method, active/candidate/retry role, outcome, count, mean, maximum, optional jitter and age at flush of the last result. Jitter is the mean absolute difference of successive durations in a window. |
| `traffic.json` | Cumulative tx/rx, window sent/received, up_bps/down_bps in bytes per second, duration, direction-specific data packet counts, resets, idle/unanswered periods, dropped observations or legacy recent handshake. |
| `dns.json` | Aggregated visible answers, server errors, refusal, non-existent names, empty/truncated answers, timeouts and durations. |
| `android-system.json` | Activity resume/pause, screen, battery optimization exemption, power saver, Doze, Data Saver, background restrictions, memory trim levels, queue gaps and Android process exit codes. A process exit includes the original occurrence time if Android supplies it. |
| `simulator-feedback.json` | Random report ID, app version, generation time, truncation and the validated events. Each category file uses an `events` array. The private importer reads only this projection and ignores all human prose. |

The separate simulator stores these observations for 30 days in private review. A switch or conflicting access attribution prevents assigning a single carrier. Filter the timeline by event type or failed checks. Live records are excluded from calibration, default changes and automated proposals. Any model change needs separate human review and approval. The phone needs no simulator, cloud instance or additional service.

[Persian documentation](live-diagnostics.fa.md) · [Verification record](live-diagnostics-verification.md)
