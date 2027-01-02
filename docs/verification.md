# Verification results

## Route reliability in 0.0.29

The automated tests use enrolled, private test endpoints. These results establish interoperability on the tested paths. They cannot establish availability in a particular country.

| Check | What the test requires |
| --- | --- |
| Upgrade compatibility | A 0.0.28 client with its original file and a 0.0.29 gateway, plus a 0.0.29 client with an original file and a 0.0.28 gateway. All 34 original methods must pass in both directions. |
| ECH | All 26 eligible variants must return verified payloads. An unsupported gateway or a mismatched ECH configuration must fail the ECH check. |
| Optional companion | A loopback SOCKS5 fixture must observe real proxy handshakes for all 20 TCP variants. Without the companion the same checks must be skipped. |
| Recovery | The monitor tests a persistent TCP connection, switches to a verified standby when the first listener stops, reports an outage when both stop and recovers when one returns. Five cycles run on loopback. |
| Packet size | A local relay drops UDP payloads above 1,372 bytes. The OpenVPN UDP test verifies TCP and UDP payloads through this link. |
| Android | Import the original profile before installing the new APK over the previous version. Verify that the profile survives and that an enhanced file can then be imported. |

The AmneziaWG engine uses the June 2026 upstream release `v0.2.19`. Its per-device state avoids a cross-device write during shutdown in the older `v1.0.4` branch. Both ends continue using WireGuard-compatible settings.

The pinned gVisor dependency has an ARM64 race-build limitation. Its race-only assembly loads both compare-and-swap operands into the same register. For local race checks we used an isolated copy with the new operand loaded into the register used by the store. Normal builds use the unmodified dependency. The release binaries and the regular tests do not include that test-only change.

See [the upgrade guide](reliability.md) for the distinction between an original method, a client path and a payload check.

## Multi-method VPN profiles in 0.0.23

The [66-project review](library.md) maps 20 projects to 34 routes. The tests below cover COLT's own paired implementations. They do not establish compatibility with every upstream release or reachability on a public network. [Reproduction steps](methods.md) · [Per-route results and timings](results/methods.json)

### Device routing and fallback

The local simulator ran 18 containers with one active Linux arm64 client using a real TUN interface. Limits totaled 1,022 MiB and two CPU cores. The gateway permitted one private destination. A firewall rule prevented direct traffic from the client to that address. The server counted ordinary application traffic separately from route tests.

Five fresh trials of the final build each passed all 34 diagnostics. Dropping WireGuard traffic then produced exactly one failure, with 33 passes and zero skips. On the running VPN, both selectors moved to OpenVPN over TCP. Each trial recorded a separate application flow on the primary and backup, rejected an HTTPS request during total loss, and recovered automatically when the rules were removed.

| Five trials | Minimum | Median | Maximum |
| --- | ---: | ---: | ---: |
| WireGuard loss to selecting OpenVPN | 903 ms | 1,161 ms | 1,267 ms |
| WireGuard loss to a verified new HTTPS response | 912 ms | 1,177 ms | 1,291 ms |
| Blocking all listeners to confirmed offline | 11,735 ms | 11,814 ms | 11,915 ms |
| Restoring connectivity to a verified new HTTPS response | 376 ms | 434 ms | 1,423 ms |

The client used a monotonic clock for the first two intervals. The last two include Docker control overhead. These timings describe one lab profile and network. A previously open TCP stream may still need to reconnect.

In the sequential test we kept one process and profile active, then blocked each listener in profile order. The server observed application flows on **33 TCP routes and 30 UDP routes**, covering all 34 entries. The application fetched a certificate-verified HTTPS response and checked a random 512-byte UDP reply wherever the corresponding payload was supported. Once UDP routes ran out, UDP stopped and HTTPS continued on the two Naïve routes. After the last listener was blocked, both requests failed.

The first development run stalled on an existing SSH session. Giving each SSH stream its own cancellable session fixed that problem. An earlier selector also repeatedly tried unavailable standbys. It now checks the next eligible entry in profile order. Another run skipped routes under memory pressure. The final device setup moves 80 MiB of the existing budget from the controller to the two endpoints. The sequential test passed after those changes. Its timings include Docker orchestration, and declaring a payload completely offline took 11–13 seconds.

### Platform checks

A separate local gateway accepted a replacement profile on all 34 routes after a live revocation. Reusing the old file against those same listener ports produced 34 failures with no skips.

| Platform | Verified locally |
| --- | --- |
| Linux CLI | All 34 profile checks passed. In a separate offline Docker test all 63 payload combinations transferred fresh data with IPv6 enabled and again with IPv6 disabled. |
| Android | An Android 15 arm64 emulator imported the same file used by the Linux CLI. All 34 checks passed. Blocking WireGuard produced 33 passes and one failure. A separate TCP echo succeeded on WireGuard and again on OpenVPN after automatic switching. |
| macOS | The universal app's helper imported the same file on Apple silicon. The emulator gateway address was changed to loopback for the host test. All 34 checks passed. The host's system routes were left alone. |
| Windows | x64 and ARM64 clients cross-built and passed static checks. Native Windows import, diagnostics and routing remain unverified. |

Debian and Ubuntu smoke checks passed on Linux arm64 and amd64. The Go test suite passed with the race detector on Linux amd64. On arm64 the short race suite passed. The full arm64 race run stalled during networking tests and remains unverified.

### Android 0.0.23 profile import

The public 0.0.22 APK rejected the version 2 file in the Android file picker. It accepted a version 1 VPN file and a transfer file. The signed 0.0.23 APK installed over 0.0.22 on an Android 15 ARM64 emulator and kept both existing profiles.

On the upgraded installation, **Open device VPN** → **Import VPN profile** → **Downloads** accepted the original 34-method file. The profile remained available after stopping and reopening COLT. On a clean installation, **Import profile** on the home screen opened the VPN screen and imported the same file. These checks used Android's document picker. Copying a profile directly into app storage skips the code under test.

The VPN picker rejected an unsupported future version, an incomplete version 2 file and a transfer profile. Each rejection preserved the working VPN profile. Importing the VPN file through the home screen also preserved the separate transfer profile.

**Test All Methods** reported 33 passed, 1 failed and 0 skipped on each installation. The TCP check over OpenVPN UDP timed out both times. Its UDP check passed. The connected VPN selected WireGuard for TCP and UDP. A separate Android app confirmed VPN transport and received HTTP 200 from an HTTPS request to example.com. This verifies connectivity from the tested emulator and network only.

For future releases, test both a clean install and an upgrade from the previous signed APK. Check the displayed version, select the file through each import button, restart the app and confirm the method count. Verify that a rejected file leaves the saved profile intact. Record import, per-method checks and live traffic as separate results.

The following sections record earlier versions, devices and file transfer experiments separately.

## Test All Methods in 0.0.22

The macOS app on Apple silicon, the signed Android app in a local emulator, and the x64 and ARM64 Linux CLIs in Docker each ran the same VPN profile against an existing gateway, one at a time. Each run passed all five checks. The gateway recorded a fresh WireGuard handshake and traffic in both directions. The four DNS checks used UDP, TCP, HTTPS over HTTP/1.1 and HTTPS over HTTP/2 through that one tunnel. These results cover the tested gateway, resolver and network at the time of each run.

An unreachable gateway produced one failed handshake and four skipped checks on Android. With the HTTP/1.1 transfer listener disabled locally, Android and the CLI reported the failure and still verified the HTTP/2 listener. The CLI returned a nonzero exit code and kept the report. The Linux smoke tests ran on Debian and Ubuntu for x64 and ARM64.

The Windows x64 and ARM64 applications passed cross-build and static checks. Under Wine, the x64 app imported an offline test profile and displayed the failed local UDP socket check and four skipped checks. Wine lacked the required socket operation. A live gateway test on native Windows remains unverified for this version.

## Nine simultaneous clients

The acceptance run used 18 local simulator containers with limits totaling 1,022 MiB of memory and two CPU cores. All nine clients showed overlapping verified progress in each of 13 cases. All **117 files** matched their expected length and SHA-256 digest. The simulator completed every recording with zero recorder drops. The archived recordings contain 283 capture segments in total.

| Case | Verified transfers | Recovery timing |
| --- | ---: | --- |
| Healthy download | 9 of 9 | No interruption |
| Loss of the primary HTTPS path, both path orders and transfer directions | 36 of 36 | Every measured switch took 87 to 845 ms |
| Complete simulated international shutdown, upload and download | 18 of 18 | All restoration windows placed recovery below 2 seconds |
| One client process restarted, upload and download | 18 of 18 | The other eight clients advanced during each restart |
| Server process restarted, upload and download | 18 of 18 | 9 download recoveries measured 1,237 to 1,424 ms |
| Both endpoint processes restarted, upload and download | 18 of 18 | Receiver restart timing remained inconclusive where the clock changed |

The full outage paused progress for up to 3,087 ms. The longest upper bound after routing was restored was 959 ms. The same check had failed before independent dial and TLS handshake limits were added. Those limits prevented expired connection attempts from accumulating while the routes were down.

Across 54 Docker samples, the largest aggregate memory reading was **487.45 MiB** and the largest CPU reading was **0.6185 cores**. The samples exclude the host, Docker VM and host archive verification process. They can miss short spikes.

The acceptance suite used one trial per case. The matrix defaults to five repetitions. These measurements describe the tested settings and traffic in the simulated lab.

## Additional network scenarios

A single-client matrix ran both directions and both orders of the HTTPS paths across DNS, IP reachability, HTTP, HTTPS, regional outage, bandwidth, packet loss and latency. It completed all **32 trials** and verified each archive. The DNS check failed as expected while the simulator suppressed the lookup. HTTP, HTTPS and bandwidth rules applied to their original simulator fixtures, with the COLT file path as a control.

All four packet loss trials completed. Four recovery intervals exceeded two seconds under the tested loss settings. The longest was **3,425 ms**. Some restart trials could verify delivery but could not compare timing across receiver clock segments.

## Standalone build and demo

A clean source snapshot that excluded the optional simulator integration passed the Go tests, packaging and CLI smoke tests on Debian Bookworm and Ubuntu 24.04. The independent Compose demo verified a 2 MiB download and a 1 MiB upload. The upload completed on its second attempt after the HTTP/1.1 fixture was made unavailable.

## Device-wide Android VPN

The Android debug app connected over Wi-Fi to the standalone COLT gateway running in its own local Docker network. Android installed both default routes on COLT's VPN interface. The server recorded a WireGuard handshake and the test peer's byte counters. This gateway used IPv4 egress.

YouTube opened in the foreground on the connected phone, loaded the selected NASA clip, and recorded a playback position of 56.192 seconds. During a separate 20-second observation window from launch, Android's YouTube app counters increased and the COLT gateway sent 2,697,632 WireGuard bytes to the phone. The same peer received 896 WireGuard bytes during a five-second idle sample before launch. The following gateway totals cover all forwarded device traffic during the observation window. [YouTube test clip](https://www.youtube.com/watch?v=xSdHina-fTk)

| Server counter | Packets | Bytes |
| --- | ---: | ---: |
| Forwarded download, all transports | 2,335 | 2,610,214 |
| Forwarded download, UDP/443 | 2,219 | 2,601,476 |
| Forwarded download, TCP/443 | 90 | 5,104 |

The outer transport was WireGuard over UDP. The forwarded counters classify inner traffic by the transport and port visible at the gateway.

## Amazon Linux EC2 gateway

The standalone Docker Engine launcher ran on an existing x86-64 Amazon Linux 2023 EC2 instance. The container used the host's WireGuard kernel module, a dedicated Docker network, a private state volume, and an IPv4 listener on UDP 51820. The IPv4-only configuration started successfully with IPv6 disabled on the gateway interfaces.

The Android app imported an EC2 profile, registered a WireGuard handshake, and routed a live HTTPS address check through the gateway. Chrome displayed the same public IPv4 address that EC2 reported for the instance. The gateway recorded 144,228 received and 251,212 sent tunnel bytes, including 233,713 downstream bytes forwarded over IPv4. The test stopped the phone's VPN connection after verification.

## Shared desktop VPN profiles

The macOS application launched on Apple Silicon and its bundled helper imported the original COLT VPN `.colt` profile. The native Windows ARM64 application opened in a local Windows 11 preinstallation environment and accepted the same file through its profile picker. Windows x64 and ARM64 executables and a universal macOS application were built. Android retained the same profile bytes in its private storage.

The shared profile stayed disconnected during import testing. In a separate test on an isolated local Windows 11 ARM64 virtual machine, COLT started the signed WireGuard engine with a loopback-only test profile. Windows installed `0.0.0.0/0` and `::/0` on the tunnel interface and removed both routes when COLT disconnected.

The profile parser was also tested against executable WireGuard hooks and profiles that omit one of the default routes.

## Android on a physical phone

The debug APK ran on an arm64 Android 15 phone connected by USB to a standalone loopback COLT server. The app imported a profile through Android's file picker and reported successful checks over HTTP/1.1 and HTTP/2.

- An 8 MiB download completed and passed verification over HTTP/1.1.
- A 32 MiB upload began over HTTP/1.1. The server made that listener unavailable after 1 MiB. The same upload finished and verified over HTTP/2 on its second attempt. The server measured 66 ms between the last confirmed chunk on HTTP/1.1 and the first confirmed chunk on HTTP/2.
- A second 32 MiB download had verified 1,245,184 bytes when the app process was stopped. Reopening the app resumed the transfer automatically. The local file matched the saved SHA-256 digest.
- The server's live counters recorded the protocol, Android client category, retry and byte counts. The phone exported a report containing the selected transfer and its profile's path checks.
- The Android setting changed the journal cap from 50 MB to 1 MB. The new value survived an app update. During a 128 MiB upload with a manual pause and resume, the app evicted its oldest log segments. The largest sampled journal size was 993,759 bytes.

These results cover transfers within COLT through USB forwarding.

## Larger files and packaging

A separate isolated loopback test restarted the receiver just after 60 MB of a **100 MB file** had been verified. In both directions the transfer resumed, reached exactly 100,000,000 bytes and passed the file check.

The CLI smoke tests passed on Debian Bookworm and Ubuntu 24.04 with the Linux amd64 and arm64 binaries. The Go tests passed with the race detector. They check partial writes, duplicate receipts, file corruption, the two-second boundary, clock changes, privacy, archive quotas and archive verification.

The 10-client preview allocated 1,116 MiB and 2.14 CPU cores across 20 containers. It rejected the default budget and fit when previewed against a 1,200 MiB, 2.3-core allowance. The expanded layout was previewed only.

## Coverage

The file transfer acceptance results apply to the two standard HTTPS fixture paths, the simulator's DNS fixture and the installed curl checks. The research catalog is an index of sources and coverage gaps. A project with only a reference entry has no COLT execution result.

[Simulator source snapshot](https://github.com/irandigitalresistance/iran-censorship-simulator/tree/8cfb38822825ffcf979fd7267a6c8c1cea6795aa) · [Library source snapshot](https://github.com/irandigitalresistance/censorship-bypass-library/tree/de053868f1725902d1ab34fd3d6c1fffec22dda3)
