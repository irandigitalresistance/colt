# COLT

COLT runs repeatable file transfer experiments in the Iran Censorship Simulator. The Linux client sends or receives a generated file. The server verifies what arrives. If a simulated connection fails, the client can switch between two standard HTTPS paths and continue from the last verified position. Each client remembers its work across a process restart.

The default topology runs nine clients on one server across three simulated providers and three locations per provider. The full recording stays local. A separate diagnostic report matches both logs and keeps private client details out of the export.

[Network simulator](https://github.com/irandigitalresistance/iran-censorship-simulator) · [Research library](https://github.com/irandigitalresistance/censorship-bypass-library) · [Experiments](docs/experiments.md) · [Verification results](docs/verification.md)

## Build

The local build needs Docker and Compose. The simulator runner also needs Python 3.9 or later and a checkout of the simulator. The build generates two static Linux executables for amd64 and arm64 plus copies for the local host.

~~~sh
./lab/build.sh
~~~

If Go 1.26 is already installed on Debian or Ubuntu, the CLIs can also be built directly.

~~~sh
go build -trimpath -o colt-server ./cmd/colt-server
go build -trimpath -o colt-client ./cmd/colt-client
~~~

## Run the simulator

With the simulator in a sibling folder named `filtering`, preview the default topology and then run the acceptance suite.

~~~sh
python3 lab/colt_lab.py preview
python3 lab/colt_lab.py verify --build-simulator
~~~

Use `--simulator` for a different checkout path. To reuse a local simulator image, set `--image` to its tag and omit `--build-simulator`. The runner creates a separate Compose project and a private work directory. Its dashboard is published on a loopback port chosen by Docker. Use `--keep` to leave the test project up for inspection.

The resource preview lists client count, limits, estimated storage and comparable measurements. The default budget is **1 GiB RAM and two CPU cores** for all 18 containers. A higher budget is explicit. For example, `--server-mib 96 --memory-mib 1100` raises the server allocation and the overall allowance. Use a new project, prefix and work directory for a different topology or resource profile.

A successful case writes a diagnostic report under `.work/lab/cases/` and an indexed ZIP under `.work/lab/archive/`. The runner verifies the archive before releasing the corresponding completed recording from the simulator. It retains partial work when a case fails.

~~~sh
python3 lab/colt_lab.py stop
~~~

Use the same `--project` and `--work` values if you started an instance with custom settings.

## Start the two CLIs on loopback

Use a private working directory. These commands create two profiles for a standalone test. Omit `--clients` to generate the nine simulator client profiles, or use `--count` for a custom number of generic identities.

~~~sh
./colt-server init --state var/server
./colt-server profiles --state var/server --out var/profiles --clients alpha,beta
./colt-server serve --state var/server
~~~

Run the client in another terminal. It checks both HTTPS paths and reports the DNS check as unsupported when no simulator resolver is configured.

~~~sh
./colt-client check --profile var/profiles/alpha.colt --state var/alpha --experiment demo
./colt-client run --profile var/profiles/alpha.colt --state var/alpha \
  --experiment demo --id file-1 --direction download --bytes 2097152 --pace 150ms
~~~

Restart the client with the same command to continue the transfer. Keep the `.colt` file and state directory private. The server uses lab addresses and responds to generated fixture requests.

## Inspect a report

~~~sh
./colt-client report --experiment demo --output demo-report.json \
  --log var/alpha/events/demo.jsonl --log var/server/events/demo.jsonl
~~~

The report shows verified completion, attempts, interruptions, observed timing and inconclusive results. Give it all client and server event logs for a complete view. The archive index can be read with `colt-server archives`.

## Method coverage

The runner uses Go HTTP/1.1 and HTTP/2 over TLS, the simulator DNS fixture and the simulator's installed curl. The catalog tracks 65 upstream projects, Nova Tunneling and 67 simulator method descriptions. Only entries backed by an actual COLT test get a test result. Reference entries include a status and a source link. Use `colt-client catalog` to read the index.

The CLI targets the isolated research milestone. Tests use synthetic traffic and their results apply to the stated lab conditions.
