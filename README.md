# COLT

[راهنمای فارسی](README.fa.md)

A **version 2 VPN profile** gives the Linux CLI, Android, macOS and Windows clients one private `.colt` file for testing routes and switching between them. The original WireGuard profiles still work. A separate **transfer profile** runs repeatable file experiments on Android and the Linux CLI. COLT runs independently of the optional simulator.

## What changed in 0.0.29

You can keep your current `.colt` file. After the update, COLT checks both new connections and a connection it keeps open. If a route stops carrying data, the app looks for a working replacement. An existing app session may still need to reconnect.

An [enhanced profile](docs/reliability.md) adds up to 26 encrypted TLS handshake options (ECH) and 20 optional routes through a local SOCKS5 proxy. With 34 original methods, that gives **80 choices**. Without a local proxy, expect **20 skipped**. COLT can choose a direct connection and the gateway address may be visible. Keep the original file for older apps. [Download the release](https://github.com/irandigitalresistance/colt/releases/tag/v0.0.29).

For transfer experiments, the server provides two HTTPS listeners on separate ports. If one fails, the client can switch to the other and continue from the last verified position, even after a restart. Each client uses its own `.colt` profile and state directory. The server generates test files and verifies the received bytes.

| Default listener | Port | Purpose |
| --- | --- | --- |
| `https-h1` | `18443` | HTTP/1.1 over TLS |
| `https-h2` | `18444` | HTTP/2 over TLS |

## Applications

| Folder | Application |
| --- | --- |
| [`server/cli/`](server/cli/) | Linux server, VPN gateways, client enrollment and live metrics |
| [`client/cli/`](client/cli/) | Linux client for path checks, file transfers and reports |
| [`client/android/`](client/android/) | Android client for path checks, file transfers and device-wide VPN routing |
| [`client/windows/`](client/windows/) | Windows device VPN client |
| [`client/macos/`](client/macos/) | macOS device VPN client |

## Open a VPN profile on Android

The Android **0.0.22** release only accepts version 1 VPN files. For a multi-method file use **0.0.23** or later. Check the version under **COLT** on the home screen.

1. Save the private `.colt` attachment to **Downloads** on the phone.
2. In COLT, tap **Open device VPN** → **Import VPN profile or BALE grant**. Open **Downloads** in the file picker and choose the file.
3. Check the profile name and route count. A 34-method file stays at 34. With both optional features enabled, the same enrollment shows **80 paths**.
4. While disconnected, tap **Test All Methods**. To use the VPN, close the results, tap **Connect VPN** and accept the Android prompt.

If the picker opens on an empty **Recent** screen, use its menu to open **Downloads**. Import works offline. A successful import confirms the app can read the file. The connection test checks whether the gateway responds on your network. Share results privately and keep the profile itself out of screenshots and reports.

### Update COLT on Android

The update button is available in **0.0.26** and later. If you have an earlier version, [download the signed Android APK](https://github.com/irandigitalresistance/colt/releases/download/v0.0.29/COLT-0.0.29-Android.apk) and install it over your existing app to keep your `.colt` profile. You can get future updates from the home screen.

1. Tap **Check for updates** on the home screen. COLT shows your installed version and the latest stable release on GitHub.
2. Tap **Download** next to the version you want. **All versions** lists earlier stable Android releases too. Keep this screen open while the APK downloads.
3. After verification, tap **Install update** for a newer version. If Android asks, allow installs from COLT, return to the app and confirm the update. You can revoke that permission afterwards. Installing may interrupt your VPN.
4. To keep a copy instead, tap **Save APK** and pick a folder. For the same or an older version, saving is the only option.

Checks start only when you tap the button. GitHub and its download service can see your connection’s public IP address. COLT sends no profile, diagnostic report or credentials. The app checks the file size, GitHub SHA-256 checksum, package name, version and Android signing certificate before offering the APK. If verification fails, retry on a stable connection. Keep your current installation if the signature differs.

### Generate Diagnostics on Android, Windows and macOS

If your connection works at first and then stalls, use **Generate Diagnostics** in COLT 0.0.28 or later. Your existing VPN `.colt` profile still works.

1. Disconnect the VPN. Open **Generate Diagnostics**, choose **5 minutes** or **10 minutes** and press **Start stability test**. Keep the app open and the device awake. **Stop & save** keeps completed checks if you need to finish early.
2. COLT tries every method in your profile and sends small test messages to your gateway. It keeps checking after a failure. ISP lookup and three gateway pings are optional. The lookup shares your public IP with ipwho.is.
3. When you see **Diagnostics generated**, choose **Share**. Android opens the share sheet. Windows and macOS select the ZIP in File Explorer or Finder. **Delete** removes the local report. Other copies remain with their recipients. Share privately because timestamps and operator details can identify a participant.

A stability ZIP is capped at 2 MB. COLT keeps up to three recent reports. The ZIP contains timing, data sizes, failed checks, recoveries, network observations and a simulator import. No packet contents, VPN keys or persistent device IDs are included. [Read the report guide](docs/stability.md).

For an outage **while connected on Android**, open **Generate Diagnostics** and choose **Package recent VPN history** before disconnecting. This saves up to 30 minutes of existing observations. Use **Save ZIP** if you are offline.

[What the ZIP contains, offline saving, privacy and limitations](docs/live-diagnostics.md) · [Verification results](docs/live-diagnostics-verification.md)

### Save network details with an Android VPN test

In Android **0.0.24**, open **Device VPN** and tap **Test All Methods** while disconnected. After the test, **Copy results** copies only the method log. To share the network context as well, choose **Network report** → **Review ZIP** → **Save ZIP**. Review the JSON first. Send only `COLT-network.zip` privately, and keep the original `.colt` file to yourself. The separate transfer screen exports a different report.

The report contains a random session ID, UTC date, app and profile versions, elapsed times, individual method results, and separate TCP and UDP checks for multi-method profiles. Android supplies the connection type, changes during testing, default IP routes, DNS counts, Private DNS mode, MTU, metering, roaming and link speed estimates where available. Speeds are estimates. On mobile networks, you can remove carrier and network code details. The operator catalog covers 51 providers and uses [published mobile network codes](https://www.itu.int/dms_pub/itu-t/opb/sp/T-SP-OB.1260-2023-OAS-PDF-E.pdf#page=9) where available.

You decide whether to add any of the following details.

- **Look up ISP** makes an optional HTTPS request to [ipwho.is](https://ipwhois.io/documentation). The service sees your public address. COLT keeps the network number (ASN) and whether the country estimate matches Iran. A shared exit can belong to a different provider. You can remove this result.
- **Check gateway** sends three pings to the gateway in a version 2 profile. The report includes reply times and TTL values. The return hop count assumes a starting TTL of 64, 128 or 255. No intermediate routers are identified. Missing replies leave the hop count unknown.
- **Your provider** and **Region or province** are optional. A provider, area and date together may identify a participant. If the connection changed, repeat the test on one network.

No IP addresses, Wi-Fi names, subscriber identifiers, device identifiers, keys or browsing data are exported. There is no automatic upload. The optional [simulator review tool](https://github.com/irandigitalresistance/iran-censorship-simulator) can import the single `report.json` in the ZIP with a build supporting `colt-diagnostics/v1`. The app works independently.

## Test All Methods

Import the VPN `.colt` profile, then choose **Test All Methods** on macOS, Windows, or Android’s **Device VPN** screen. Disconnect COLT first so the gateway sees only one session for this peer. The test uses an in-memory tunnel and leaves your device routes in place.

### Multi-method VPN profiles

**[BALE Meet](docs/bale.md)** is optional. Import the original VPN profile first, then import the separate private client grant to enable BALE. With a matching server grant, a full 34-method v2 profile can use all 35 methods without changing the file. Live BALE service access remains unverified. Local tests use a private LiveKit room.

The **35 base methods** come from [a review of 66 projects](docs/library.md). Twenty-one projects map to linked code or shared protocols. The count includes transport variants and a separately tested WireGuard implementation. Tools such as control panels and resolvers have other roles.

The client sends fresh data over each configured route and verifies the reply. A working backup cannot mask a failed check. The live VPN chooses separate TCP and UDP routes, switches when a path fails, and keeps checking after a complete outage. Applications may need to reopen existing connections.

Use `vpn init --methods all` with a fresh gateway directory, then `vpn enroll` once per client. An old WireGuard file lacks the additional credentials. With an empty `--allow` list, only the gateway verifier is reachable. Explicitly allow the lab destinations and resolver when testing application traffic. The CLI and apps share the same profile format.

[Create a profile and reproduce the lab test](docs/methods.md) · [Verification results](docs/verification.md)

### Legacy WireGuard profiles

- **WireGuard / UDP** checks for a fresh authenticated reply from the configured gateway. If the gateway uses a hostname, COLT checks its DNS lookup first.
- **DNS / UDP** and **DNS / TCP** request an IPv4 answer for `example.com` from each configured resolver through that tunnel.
- **DNS over HTTPS** checks HTTP/1.1 and HTTP/2 separately on recognized Cloudflare, Google and Quad9 resolver addresses. COLT validates the certificate, HTTP version and DNS answer. Other resolvers show these checks as skipped.

Each row shows the outcome and elapsed time. A handshake timeout can mean the address or keys are wrong, the gateway is down, or the network is blocking UDP. A successful handshake followed by DNS failures points to the tunnel addresses, forwarding or the resolver. The DNS rows measure traffic through WireGuard.

For a **transfer** profile, use **Test All Methods** in Android’s **Transfer server** section. It checks every configured HTTPS listener and the optional test DNS service, continuing after a failure.

The CLI accepts either type of profile. It prints a JSON report, or saves it with `--output`, and returns a nonzero exit code if a check fails. Share the results privately and keep the profile key with its intended user.

~~~sh
colt-client test-all-methods --profile device.colt --output results.json
~~~

## Build on Linux

Use Go 1.26.8 or later. The first client build downloads the WireGuard and networking dependencies pinned in `go.mod`.

~~~sh
git clone git@github.com:irandigitalresistance/colt.git
cd colt
mkdir -p build
go test -tags with_gvisor,with_quic ./...
go build -tags with_gvisor,with_quic -trimpath -buildvcs=false -o build/colt-server ./server/cli
go build -tags with_gvisor,with_quic -trimpath -buildvcs=false -o build/colt-client ./client/cli
~~~

If you have Docker, `./scripts/build.sh` builds both CLIs for Linux amd64 and arm64 and for the local host. The Linux binaries go under `build/linux/`. Run `python3 scripts/package.py` after that build to create the two tarballs and their SHA-256 checksums under `build/packages/`.

## Run on one machine

In the first terminal, initialize the server and generate a profile. The default listen address is `127.0.0.1`. The server creates a local TLS certificate, and the profile carries the trust certificate and a private client credential.

~~~sh
./build/colt-server init --state var/server
./build/colt-server profiles --state var/server --out var/profiles
./build/colt-server serve --state var/server
~~~

In a second terminal in the same checkout, check both listeners and run a download.

~~~sh
./build/colt-client check --profile var/profiles/client-1.colt \
  --state var/client-1 --experiment first-run

./build/colt-client run --profile var/profiles/client-1.colt \
  --state var/client-1 --experiment first-run --id download-1 \
  --direction download --bytes 8388608 --pace 150ms
~~~

The download is 8 MiB. The pause between chunks gives you time to interrupt it with **Ctrl+C**. Rerun the same command with the same profile, state directory, experiment, transfer ID, direction and size to resume it. Use a new transfer ID and `--direction upload` to try the other direction. Files are generated automatically, with a maximum fixture size of 128 MiB.

When a transfer completes, the client prints the verified length, SHA-256 digest and number of attempts. The receiver keeps the file and checkpoint in its state directory. The optional DNS check appears as unsupported when no test resolver is configured. Both HTTPS paths work independently of that check.

## Run on two private hosts

Initialize the server with `--address` set to its own private IPv4 address. The client must be able to reach both configured ports on that address. If you change the ports with `--h1-port` or `--h2-port`, use the generated profile to give the client the new settings.

You can issue individually named profiles with one command.

~~~sh
./build/colt-server profiles --state var/server --out var/profiles \
  --clients laptop,desktop
~~~

Copy only the matching `.colt` file to each client over a trusted channel and give it file permissions `0600`. Keep server state, issued profiles and the client state directories private. The server can stay online as you add clients. Use a separate state directory for each client.

## Build and connect the Android app

Build on Linux or macOS with Go 1.26.8+, a JDK (17 or later), and the Android SDK. Install the Android API 36 platform, Platform-Tools and NDK 28.2.13676358 in Android Studio's SDK Manager. Set `ANDROID_HOME` if the SDK is installed outside its default location.

~~~sh
./scripts/build-android.sh
adb install -r client/android/app/build/outputs/apk/debug/app-debug.apk
~~~

The debug APK supports Android 8.0 or later on 64-bit ARM and x86. Give the phone its own `.colt` profile and connect it to the same private network as the server. In COLT, choose **Import profile**, then **Test All Methods**. Pick a size and **Download** or **Upload**, then select **Start transfer**. **Pause** saves the verified position until you choose **Resume transfer**. Reopening the app after an unexpected stop resumes an active transfer. The app creates and verifies test files in its private storage. These controls run COLT file transfers. **Open device VPN** opens the separate device-routing controls.

For an Android device connected by USB with USB debugging enabled, you can test with a loopback server and a loopback profile. Forward the two configured server ports over USB.

~~~sh
adb reverse tcp:18443 tcp:18443
adb reverse tcp:18444 tcp:18444
~~~

Remove the two mappings after the test with `adb reverse --remove tcp:18443` and `adb reverse --remove tcp:18444`. The private network setup requires no USB forwarding.

## Legacy WireGuard gateway for version 1 profiles

The **Device VPN** screen imports the portable `.colt` VPN profile and routes Android app traffic through a WireGuard gateway over UDP. The phone must be able to reach the configured gateway address. The gateway forwards IPv4 by default and routes IPv6 when you enable IPv6 egress on a server with working IPv6 connectivity. [Android VPN routing](https://developer.android.com/develop/connectivity/vpn) · [WireGuard](https://www.wireguard.com/quickstart/)

To run the Linux gateway in Docker, replace the example address with the computer's LAN address. Use the same address in the published endpoint when the phone is on that LAN.

~~~sh
export COLT_VPN_BIND_IP=192.168.1.20
export COLT_VPN_PORT=51820
docker compose -f compose.vpn.yaml build gateway
docker compose -f compose.vpn.yaml run --rm --no-deps gateway vpn init \
  --state /state --endpoint "$COLT_VPN_BIND_IP:$COLT_VPN_PORT"
docker compose -f compose.vpn.yaml run --rm --no-deps gateway vpn enroll \
  --state /state --client phone --output /state/phone.colt
docker compose -f compose.vpn.yaml up -d gateway
docker compose -f compose.vpn.yaml cp gateway:/state/phone.colt ./phone.colt
chmod 600 phone.colt
docker compose -f compose.vpn.yaml exec -T gateway rm /state/phone.colt
~~~

Transfer the profile privately. In the Android app, open **Device VPN**, select **Import VPN profile**, and choose **Connect VPN**. Approve the Android connection request. COLT shows when the gateway handshake completes. You can leave the COLT screen while the VPN is connected. Use **Disconnect VPN** when finished.

~~~sh
docker compose -f compose.vpn.yaml exec -T gateway \
  colt-server stats --vpn --state /state --watch
~~~

The server shows the VPN transport and each peer's handshake and byte counts, plus aggregate forwarded TCP and UDP traffic. The TCP/443 and UDP/443 rows count traffic by its transport and port. Add `--json` to get one JSON snapshot per update. You can revoke a profile with `colt-server vpn revoke --state /state --client phone` inside the gateway container.

You can also run the gateway directly on Linux. Install `wireguard-tools`, `iproute2` and `nftables`, enable forwarding in the gateway's network namespace, and use the same `vpn init`, `vpn enroll` and `vpn serve` commands. Set `--egress` to the interface used to reach the internet. Use `--ipv6-egress` at initialization if the gateway has an IPv6 uplink and IPv6 forwarding is enabled. The phone sends both address families into the VPN while connected.

### Update COLT on Windows and macOS

Starting with desktop version **0.0.27**, select **Check for updates** on the main screen. You can do this without a VPN profile. COLT shows the installed version and selects the newest stable [GitHub release](https://github.com/irandigitalresistance/colt/releases) that includes a build for your computer. An Android-only release won’t appear in the list.

1. Choose a **Version**. Select **Release notes** to read what changed.
2. Select **Download**. Windows picks the x64 or ARM64 executable automatically. The Mac ZIP includes both Apple silicon and Intel builds. You can cancel or retry.
3. Use **Show in Explorer** or **Show in Finder** to find the verified file in **Downloads**. Existing files are kept. To switch versions, disconnect the VPN and quit COLT first. On Windows, open the new EXE. On Mac, unzip the archive and move **COLT.app** to Applications.

COLT checks the size, SHA-256 checksum published by GitHub and package format before saving. It never opens the downloaded file or replaces the app automatically. GitHub and its download service can see your public IP address when you check for or download updates. Your profile and diagnostic reports stay on the device.

### Windows and macOS with version 1 profiles

Both desktop clients import the same `.colt` profile used by **Device VPN** on Android. Move one profile between devices, or issue a separate `.colt` profile for each device that will connect at the same time.

- **Windows 10 or 11.** Install WireGuard for Windows, then run the COLT executable for x64 or ARM64. Choose **Import profile…**, select your `.colt`, and use **Connect VPN**. Windows requests administrator approval when COLT changes the tunnel service. Build both executables with `./client/windows/build.sh`. [WireGuard installer](https://www.wireguard.com/install/) · [Windows tunnel service](https://git.zx2c4.com/wireguard-windows/about/docs/enterprise.md)
- **macOS 13 or later.** Install the engine with `brew install wireguard-tools`. Build the universal app with `./client/macos/build.sh`, then move **COLT.app** to Applications. Use **Import profile…** and **Connect VPN**. macOS requests administrator approval when COLT changes system routing. [WireGuard tools for macOS](https://formulae.brew.sh/formula/wireguard-tools)

The desktop build artifacts go under `build/clients/`. COLT prepares its own private WireGuard engine configuration from the imported profile. Transfer your `.colt` file privately because it contains the peer's key.

### Run on an existing Linux server with Docker Engine

The Docker Engine launcher also works without Compose. Build the image locally and transfer it with `docker save` and `docker load` if the server should receive a prebuilt image. Choose a build platform matching the server, such as `linux/amd64` or `linux/arm64`.

~~~sh
docker build --target vpn --tag colt:vpn .
sudo ./server/deploy/vpn-docker.sh init --endpoint vpn.example.com:51820
sudo ./server/deploy/vpn-docker.sh enroll --client phone --output /state/phone.colt
sudo env COLT_VPN_BIND_IP=192.168.1.20 ./server/deploy/vpn-docker.sh start
sudo ./server/deploy/vpn-docker.sh stats --watch
~~~

The launcher creates a dedicated container, network and state volume. You can set `COLT_VPN_CPUS` and `COLT_VPN_MEMORY` when you start it. Copy the profile with `docker exec colt-vpn-gateway cat /state/phone.colt`, directing the output into a private file with permissions `0600`.

On EC2, bind the listener to the instance's private IPv4 address and advertise its reachable public address in `--endpoint`. The instance's security group must allow inbound UDP 51820 from the networks clients use. Use an existing public address. An automatically assigned public IPv4 address can change after the instance is stopped and started. Traffic through the gateway counts toward the instance's ordinary AWS usage. [EC2 security groups](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-security-groups.html) · [EC2 addressing](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-instance-lifecycle.html) · [EC2 pricing](https://aws.amazon.com/ec2/pricing/on-demand/)

## Try a controlled interruption

Start a longer transfer with a fresh ID and `--condition path-loss`. While it runs, open a third terminal and make the first HTTPS listener return unavailable. This changes the response from COLT's own listener.

~~~sh
./build/colt-server fault --state var/server \
  --method https-h1 --mode unavailable
~~~

The client can continue on `https-h2` using the same transfer ID. Restore both listeners when the test ends.

~~~sh
./build/colt-server fault --state var/server --mode ready
~~~

You can also restart either CLI during a transfer to test its saved checkpoint. Use the same state on restart. A missing measurement across different receiver clock segments is reported as inconclusive.

## Live server metrics

~~~sh
./build/colt-server stats --state var/server --watch
./build/colt-server stats --state var/server --json
~~~

The server updates its local snapshot once a second. Each listener shows the HTTP protocol it actually received, requests and operations, in-flight work, response codes, client type, retries, byte counts, completed transfers, request timing and integrity failures. The counters cover the current server process. The snapshot also shows the current fixture condition and journal use.

## Rolling logs, reports and archives

The server CLI, client CLI and Android app each keep a rolling event journal. The default cap is **50 MB (50,000,000 bytes)** per state directory across all experiments. When the journal needs room, it removes its oldest entries in batches. The limit persists with the state directory and applies to the managed journal. Explicit exports and fixture files have their own storage.

On the command line, set `--log-max-mb` on `colt-server serve` or `colt-client check` and `run`. Use **Log limit** in the Android app. Both CLI `logs` commands can also update the limit and export retained events.

~~~sh
./build/colt-server logs --state var/server --log-max-mb 20 \
  --experiment first-run --output var/server-events.jsonl
~~~

After a run, combine the retained client and server events into a report.

~~~sh
./build/colt-client report --experiment first-run --output var/report.json \
  --log var/client-1/events \
  --log var/server/events
~~~

The report shows both sides' observations, verified progress, retries, recovery times and final file checks. On Android, **Export report** saves the client-side observations for the displayed transfer and its profile’s path checks. Both reports use temporary labels in place of client and transfer identifiers. Review it before sharing. Profiles, server private keys and original event journals belong in private storage.

Export both sides before archiving a finished run. Verify the resulting ZIP using the same server CLI.

~~~sh
./build/colt-client logs --state var/client-1 --experiment first-run --output var/client-events.jsonl
./build/colt-server logs --state var/server --experiment first-run --output var/server-events.jsonl
./build/colt-server archive --directory var/archive --experiment first-run \
  --file report.json=var/report.json \
  --file logs/client-1.jsonl=var/client-events.jsonl \
  --file logs/server.jsonl=var/server-events.jsonl

./build/colt-server verify-archive --file var/archive/first-run.zip
./build/colt-server archives --directory var/archive
~~~

## Run the standalone Docker demo

You only need Docker with Compose and this checkout. The demo builds its own image and keeps the server and client on an internal Docker network.

~~~sh
docker compose build server
docker compose run --rm --no-deps server init --state /state --address 10.253.241.10
docker compose run --rm --no-deps server profiles --state /state --out /profiles
docker compose up -d server
docker compose run --rm client
~~~

Initialize the server volume once. The last command prints the verified download result. Use `docker compose logs server` to inspect startup and `docker compose down` to stop the demo while retaining its named volumes. If the subnet overlaps an existing Docker network, set `COLT_DEMO_SUBNET` and `COLT_DEMO_ADDRESS` to an unused private range and use the same server address at initialization.

## Commands and optional simulator

Use `colt-client matrix` to enumerate trials for selected clients and path orders. It writes a plan you can review before running a test. Use `colt-client catalog` for the research references and their evidence status. Each subcommand provides its flags with `--help`.

To add routed outages, packet loss, latency and captures, run COLT in the optional simulator. The standalone build, loopback tests, and packaging use this checkout alone. [Simulator playground guide](docs/experiments.md) · [Verification results](docs/verification.md) · [Research library](https://github.com/irandigitalresistance/censorship-bypass-library)
