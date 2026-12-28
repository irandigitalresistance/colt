# Verification results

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

## Larger files and packaging

A separate isolated loopback test restarted the receiver just after 60 MB of a **100 MB file** had been verified. In both directions the transfer resumed, reached exactly 100,000,000 bytes and passed the file check.

The CLI smoke tests passed on Debian Bookworm and Ubuntu 24.04 with the Linux amd64 and arm64 binaries. The Go tests passed with the race detector. They check partial writes, duplicate receipts, file corruption, the two-second boundary, clock changes, privacy, archive quotas and archive verification.

The 10-client preview allocated 1,116 MiB and 2.14 CPU cores across 20 containers. It rejected the default budget and fit when previewed against a 1,200 MiB, 2.3-core allowance. The expanded layout was previewed only.

## Coverage

The acceptance results apply to the two standard HTTPS fixture paths, the simulator's DNS fixture and the installed curl checks. The research catalog is an index of sources and coverage gaps. A project with only a reference entry has no COLT execution result.

[Simulator source snapshot](https://github.com/irandigitalresistance/iran-censorship-simulator/tree/8cfb38822825ffcf979fd7267a6c8c1cea6795aa) · [Library source snapshot](https://github.com/irandigitalresistance/censorship-bypass-library/tree/de053868f1725902d1ab34fd3d6c1fffec22dda3)
