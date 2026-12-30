# Optional simulator playground

COLT runs on its own. Use the simulator when you want routed outages, named network topologies, traffic shaping or packet captures. [Standalone setup](../README.md) · [Iran Censorship Simulator](https://github.com/irandigitalresistance/iran-censorship-simulator)

## Set up the playground

The runner needs Docker with Compose, Python 3.9 or later and a simulator checkout. Place the simulator in a sibling folder named `filtering` or supply its location with `--simulator`. Build COLT, preview the topology and run the acceptance suite.

~~~sh
./scripts/build.sh
python3 lab/colt_lab.py preview
python3 lab/colt_lab.py verify --build-simulator
~~~

The runner uses a separate Compose project and a private work directory. Its dashboard is published on loopback. Use `--keep` to inspect the project after the run. To use a local simulator image, set `--image` and omit `--build-simulator`.

The default topology has 18 containers and a budget of 1 GiB RAM and two CPU cores. The preview shows the allocation, estimated storage and available measurements. Successful cases write reports under `.work/lab/cases/` and indexed archives under `.work/lab/archive/`. The runner verifies the archive before releasing the corresponding completed recording.

~~~sh
python3 lab/colt_lab.py stop
~~~

Use the same `--project` and `--work` values if you started a custom instance.

## What each case measures

Each result belongs to a client, transfer, direction, condition and ordered pair of standard HTTPS paths. A trial can include multiple attempts. The receiver checks the contents at each file position and flushes progress to disk before confirming it. The two applications verify the final file using SHA-256 from the standard library.

| Condition | What changes |
| --- | --- |
| `baseline` | Both COLT listeners stay available. |
| `path-loss` | The selected lab listener returns unavailable after partial progress. The client can retry the same transfer on the other listener. |
| `client-restart` | The runner restarts one COLT client and checks that the remaining clients keep transferring. |
| `server-restart` | The runner restarts the single COLT server during active transfers. |
| `both-restart` | The server is unavailable while both applications restart. Each transfer keeps the same identity and partial file. |
| `ip`, `regional`, `shutdown` | The simulator changes routes. The runner checks that the affected path is unavailable and then restores the routes. The regional test targets one enrolled client and leaves the others as controls. |
| `latency`, `loss` | The simulator applies traffic shaping. The capture records packets in the affected direction. |
| `dns`, `http`, `https`, `bandwidth` | Existing simulator rules affect the specific services or reply port designed for the scenario. The COLT file path is a control when those rules do not match its traffic. A healthy transfer by itself cannot establish what happened on the original service's path. |

Where a compatible path remains available, the recovery time runs from the last verified data on the old attempt to the first newly verified data on the next attempt. An interval under **2,000 ms** passes. A restart can leave timing inconclusive when it changes the receiver's clock segment. A routed outage reports the full pause. When the simulator supplies a restoration window and the receiver's elapsed clock agrees with the shared Docker clock, the report also bounds the interval from restoration.

Each path is checked before a new transfer. The DNS check looks up a fixed lab name at the simulator's resolver. The simulation runner also checks the installed curl before a transfer and while clients are active. A supporting check is reported separately from delivery.

## Run a matrix

Preview the logical trial count without starting an experiment. The standalone planner uses one default client. The simulator runner supplies its roster, so the default nine clients give 180 transfer trials per condition across two path orders, two transfer directions and five repetitions.

~~~sh
colt-client matrix --experiment conditions --conditions path-loss,shutdown --trials 5
~~~

Run the matrix through the local simulator.

~~~sh
python3 lab/colt_lab.py matrix --experiment sample --conditions path-loss --trials 5 --build-simulator
~~~

Combine finished cases across repetitions with the suite summary. It reports pending trials, verified completions, recovery timings and grouped results by provider, location, condition, direction and path order.

~~~sh
python3 lab/colt_lab.py summary --experiment sample
~~~

The host starts one group of clients at a time. Each case must fit the configured working allowance. A rerun with the same saved suite skips verified archived cases. An interrupted application resumes a transfer from its own files. If the suite stopped before completing the experiment phase, the restarted suite keeps the old case attempt and makes a fresh recording for that case so the fault and timing can be measured again.

The default simulator topology supplies nine active client containers. Use `--clients` for a subset. For a larger topology, provide a Compose configuration generated by the simulator together with its `--roster` file and choose the client services to include. Preview the resulting container limits before raising the budget. The server's `profiles` command issues new client files on demand without replacing existing identities.

## Read the evidence

Read `diagnostic.json` for the summary, groups, transfer timelines and separate probes. Each clock segment shows time relative to its first observation. Client and server log arrival order does not establish subsecond timing. One verified file can have several attempts, a late recovery or an inconclusive timing result.

The private archive contains the full simulator recording, separate experiment exports from the retained client and server journals, the trial plan, the resource samples and the diagnostic report. The verification command checks every archive entry against the saved digest.

~~~sh
colt-server archives --directory .work/lab/archive
colt-server verify-archive --file .work/lab/archive/case.zip
~~~

Use the filename printed by the runner in place of `case.zip`. A quota error keeps the original simulator recording and stops the suite. A report assembled from a planned trial manifest also lists trials for which it found no evidence. Keep private captures, enrollment files and local state outside version control.

## Add a transfer check

Add a method manifest under `methods/` with an identifier, role, supported directions and evidence label. Build from the checked-in registry and add tests for the method-specific behavior. Reuse the transfer journal, fixture verification and result schema. A method that only observes a lab service should return its own check result. The receiver is responsible for a transfer result.

The catalog comes from pinned snapshots of the sibling repositories. Regenerate it locally with `python3 lab/catalog.py` when those source snapshots change. A reference, a modeled result and an original software run are different kinds of evidence. This release's catalog does not claim that every reference has been executed.

Device VPN routes use a separate [shared registry](methods.md#extending-the-registry). Their checks run through the actual gateway and use one version 2 profile. The [device experiment](methods.md#repeat-the-local-tests) tests automatic switching and outage recovery independently of the transfer journal.

## Verify the programs

~~~sh
./scripts/build.sh
./tests/smoke-linux.sh
python3 lab/colt_lab.py verify --build-simulator
~~~

The Go tests include an interrupted write, duplicate receipt, corrupted fixture, threshold boundary, mixed clock segments, export privacy, archive quota and archive corruption. The simulator suite checks transfers against an independently read received file, then matches them to the client and server journals. It samples container CPU and memory. Samples can miss short spikes and exclude the Docker VM and host tools.
