# COLT

[راهنمای فارسی](README.fa.md)

COLT is a standalone client and server for repeatable file transfer experiments on Linux. It sends generated test files over ordinary HTTPS, verifies the received bytes, and saves progress so transfers can resume after interruptions or process restarts. It runs on one machine or between hosts on a private IPv4 network. The Iran Censorship Simulator is an optional playground for testing network conditions.

COLT has two HTTPS listeners with separate ports. A client checks both. If a path fails during a transfer, the client can switch to the other and continue from the last verified position. Each client has its own §.colt§ profile and state directory. The server handles generated test files within those experiments.

| Default listener | Port | Purpose |
| --- | --- | --- |
| §https-h1§ | §18443§ | HTTP/1.1 over TLS |
| §https-h2§ | §18444§ | HTTP/2 over TLS |

## Build on Linux

You need Go 1.26 or later. The client and server use the Go standard library.

~~~sh
git clone git@github.com:irandigitalresistance/colt.git
cd colt
mkdir -p build
go test ./...
go build -trimpath -buildvcs=false -o build/colt-server ./cmd/colt-server
go build -trimpath -buildvcs=false -o build/colt-client ./cmd/colt-client
~~~

If you have Docker, §./scripts/build.sh§ builds both CLIs for Linux amd64 and arm64 and for the local host. The Linux binaries go under §build/linux/§. Run §python3 scripts/package.py§ after that build to create the two tarballs and their SHA-256 checksums under §build/packages/§.

## Run on one machine

In the first terminal, initialize the server and generate a profile. The default listen address is §127.0.0.1§. The server creates a local TLS certificate, and the profile carries the trust certificate and a private client credential.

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

The download is 8 MiB. The pause between chunks gives you time to interrupt it with **Ctrl+C**. Rerun the same command with the same profile, state directory, experiment, transfer ID, direction and size to resume it. Use a new transfer ID and §--direction upload§ to try the other direction. Files are generated automatically, with a maximum fixture size of 128 MiB.

When a transfer completes, the client prints the verified length, SHA-256 digest and number of attempts. The receiver keeps the file and checkpoint in its state directory. The optional DNS check appears as unsupported when no test resolver is configured. Both HTTPS paths work independently of that check.

## Run on two private hosts

Initialize the server with §--address§ set to its own private IPv4 address. The client must be able to reach both configured ports on that address. If you change the ports with §--h1-port§ or §--h2-port§, use the generated profile to give the client the new settings.

You can issue individually named profiles with one command.

~~~sh
./build/colt-server profiles --state var/server --out var/profiles \
  --clients laptop,desktop
~~~

Copy only the matching §.colt§ file to each client over a trusted channel and give it file permissions §0600§. Keep server state, issued profiles and the client state directories private. The server can stay online as you add clients. Use a separate state directory for each client.

## Try a controlled interruption

Start a longer transfer with a fresh ID and `--condition path-loss`. While it runs, open a third terminal and make the first HTTPS listener return unavailable. This changes the response from COLT's own listener.

~~~sh
./build/colt-server fault --state var/server \
  --method https-h1 --mode unavailable
~~~

The client can continue on §https-h2§ using the same transfer ID. Restore both listeners when the test ends.

~~~sh
./build/colt-server fault --state var/server --mode ready
~~~

You can also restart either CLI during a transfer to test its saved checkpoint. Use the same state on restart. A missing measurement across different receiver clock segments is reported as inconclusive.

## Reports and archives

Both applications keep event journals in their state directories. After a run, combine the client and server journals into a report.

~~~sh
./build/colt-client report --experiment first-run --output var/report.json \
  --log var/client-1/events/first-run.jsonl \
  --log var/server/events/first-run.jsonl
~~~

The report shows both sides' observations, verified progress, retries, recovery times and final file checks. It uses temporary labels in place of client and transfer identifiers. Review it before sharing. Profiles, server private keys and original event journals belong in private storage.

You can archive a finished run and verify the resulting ZIP.

~~~sh
./build/colt-server archive --directory var/archive --experiment first-run \
  --file report.json=var/report.json \
  --file logs/client-1.jsonl=var/client-1/events/first-run.jsonl \
  --file logs/server.jsonl=var/server/events/first-run.jsonl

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

Initialize the server volume once. The last command prints the verified download result. Use §docker compose logs server§ to inspect startup and §docker compose down§ to stop the demo while retaining its named volumes. If the subnet overlaps an existing Docker network, set §COLT_DEMO_SUBNET§ and §COLT_DEMO_ADDRESS§ to an unused private range and use the same server address at initialization.

## Commands and optional simulator

Use §colt-client matrix§ to enumerate trials for selected clients and path orders. It writes a plan you can review before running a test. Use §colt-client catalog§ for the research references and their evidence status. Each subcommand provides its flags with §--help§.

To add routed outages, packet loss, latency and captures, run COLT in the optional simulator. The standalone build, loopback tests, and packaging use this checkout alone. [Simulator playground guide](docs/experiments.md) · [Verification results](docs/verification.md) · [Research library](https://github.com/irandigitalresistance/censorship-bypass-library)
