"""Start, preview and test COLT in an isolated simulator project."""

import argparse
import json
import math
import os
import shutil
import subprocess
import threading
import time
from pathlib import Path

from summary import save_summary
from simulator import (
    LABEL, MIB, ROUTED_CONDITIONS, SERVER, ROOT, Simulator, capture, file_digest, wait_for, write_json,
)

A, B = "https-h1", "https-h2"
ACCEPTANCE = (
    ("baseline", "download", A, B),
    ("path-loss", "download", A, B),
    ("path-loss", "download", B, A),
    ("path-loss", "upload", A, B),
    ("path-loss", "upload", B, A),
    ("shutdown", "download", A, B),
    ("shutdown", "upload", B, A),
    ("client-restart", "download", A, B),
    ("client-restart", "upload", B, A),
    ("server-restart", "upload", A, B),
    ("server-restart", "download", B, A),
    ("both-restart", "upload", B, A),
    ("both-restart", "download", A, B),
)


def arguments():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("operation", choices=("preview", "start", "stop", "verify", "matrix", "summary"))
    parser.add_argument("--simulator", type=Path, default=ROOT.parent / "filtering")
    parser.add_argument("--compose", type=Path, help="optional simulator-generated Compose file")
    parser.add_argument("--roster", type=Path, help="saved layout.json for expanded simulator configurations")
    parser.add_argument("--image", default="filtering-lab:colt")
    parser.add_argument("--build-simulator", action="store_true")
    parser.add_argument("--work", type=Path, default=ROOT / ".work" / "lab")
    parser.add_argument("--project", default="colt-lab")
    parser.add_argument("--prefix", default="10.232")
    parser.add_argument("--clients", help="comma-separated services, default nine lab clients")
    parser.add_argument("--memory-mib", type=int, default=1024)
    parser.add_argument("--cpu-cores", type=float, default=2)
    parser.add_argument("--server-mib", type=int, help="explicit server container memory limit")
    parser.add_argument("--server-cpu", type=float, help="explicit server container CPU limit")
    parser.add_argument("--recording-mib", type=int, default=2048)
    parser.add_argument("--archive-mib", type=int, default=8192)
    parser.add_argument("--archive", type=Path, help="local archive directory")
    parser.add_argument("--experiment", default="demo")
    parser.add_argument("--bytes", type=int, default=2 * MIB, help="synthetic file size per client")
    parser.add_argument("--pace-ms", type=int, default=160)
    parser.add_argument("--capture-seconds", type=int, default=90)
    parser.add_argument("--trials", type=int, default=5)
    parser.add_argument("--matrix-clients", help="limit matrix trials to selected enrolled clients")
    parser.add_argument("--conditions", help="matrix conditions or a subset of verification cases")
    parser.add_argument("--keep", action="store_true", help="leave this project running after verification")
    args = parser.parse_args()
    if not LABEL.fullmatch(args.experiment) or len(args.experiment) > 24:
        parser.error("Use an experiment label up to 24 characters")
    if not 256 * 1024 <= args.bytes <= 128 * MIB or not 0 <= args.pace_ms <= 5000:
        parser.error("Use a fixture of 256 KiB to 128 MiB and a pace from 0 to 5,000 ms")
    if not 8 <= args.capture_seconds <= 600 or not 64 <= args.recording_mib <= 65536:
        parser.error("Choose capture seconds from 8 to 600 and a recording allowance from 64 to 65,536 MiB")
    if args.archive_mib < 1:
        parser.error("Use a positive archive allowance")
    if args.memory_mib < 1 or not math.isfinite(args.cpu_cores) or args.cpu_cores <= 0:
        parser.error("Use positive limits for the lab")
    if args.server_mib is not None and args.server_mib < 1:
        parser.error("Use a positive server memory limit")
    if args.server_cpu is not None and (not math.isfinite(args.server_cpu) or args.server_cpu <= 0):
        parser.error("Use a positive server CPU limit")
    return args


def estimated_case(args, setup):
    # This mirrors the simulator estimator and adds the expected COLT fixture
    # bytes. Real capture sizes also depend on retransmissions and event traffic.
    clients = len(setup["clients"])
    fixture = clients * args.bytes
    steady = args.capture_seconds + 2
    baseline_traffic = clients * 500000 / 8 * steady
    return {
        "mode": "estimate",
        "client_fixture_mib": round(fixture / MIB, 2),
        "working_capture_mib": round((fixture + baseline_traffic) * 4.65 / MIB + 12, 2),
        "archive_budget_mib": args.archive_mib,
    }


def preview(lab):
    _, setup = lab.render()
    estimate = estimated_case(lab.args, setup)
    history = sorted((lab.work / "measurements").glob("*.json"), key=lambda path: path.stat().st_mtime, reverse=True)
    reservations = lab.work / "verification.json"
    if reservations.is_file():
        history.insert(0, reservations)
    latest = None
    for path in history:
        previous = json.loads(path.read_text())
        if previous.get("setup") != setup or previous.get("bytes") != lab.args.bytes or previous.get("pace_ms") != lab.args.pace_ms:
            continue
        latest = [case for case in previous["measurements"] if case["clients"] == len(setup["clients"])]
        if latest:
            break
    disk = shutil.disk_usage(lab.work if lab.work.exists() else lab.work.parent if lab.work.parent.exists() else ROOT)
    index = lab.archive / "index.json"
    archives = json.loads(index.read_text()) if index.is_file() else []
    print(json.dumps({**setup, "storage": {**estimate, "host_free_mib": disk.free // MIB,
                                          "indexed_archive_mib": round(sum(item["bytes"] for item in archives) / MIB, 2)},
                      "comparable_usage": latest, "measurements": "available" if latest else "unmeasured"},
                     indent=2))


def start_process(lab, case, trial, folder):
    name = trial["client"]
    output = folder / (trial["id"] + ".stdout")
    stdout = output.open("wb")
    try:
        # Keep the application PID in its own mounted state directory so only
        # this application is stopped in endpoint restart tests.
        cmd = ('echo "$$" > /colt-state/client.pid; exec env GOMAXPROCS=1 GOMEMLIMIT=12MiB '
               '/opt/colt/colt-client run --profile /colt-state/client.colt --state /colt-state "$@"')
        method_order = trial["primary"] + "," + trial["alternate"]
        args = lab.docker("exec", "-T", name, "sh", "-ec", cmd, "colt-run",
                          "--experiment", case, "--id", trial["id"], "--direction", trial["direction"],
                          "--condition", trial["condition"], "--paths", method_order,
                          "--bytes", str(lab.args.bytes), "--pace", f"{lab.args.pace_ms}ms",
                          "--deadline", f"{min(180, lab.args.capture_seconds + 30)}s")
        return subprocess.Popen(args, stdout=stdout, stderr=subprocess.STDOUT)
    finally:
        stdout.close()


def log_state(lab, client=None):
    return lab.server if client is None else lab.work / "clients" / client


def read_events(state, experiment):
    folder = state / "events"
    files = [folder / (experiment + ".jsonl"), *sorted(folder.glob(".segment-*.jsonl"))]
    marker = f'"experiment":"{experiment}"'
    entries = []
    for path in files:
        try:
            with path.open() as stream:
                for line in stream:
                    if marker in line:
                        try:
                            entries.append(json.loads(line))
                        except json.JSONDecodeError:
                            if line.endswith("\n"):
                                raise
        except FileNotFoundError:
            # The server can remove an old segment between glob and open.
            continue
    return entries

def progress(lab, name, trials):
    keys = {(t["client"], t["id"]) for t in trials}
    base = {key: 0 for key in keys}
    server = read_events(log_state(lab), name)
    for trial in trials:
        client, transfer = trial["client"], trial["id"]
        events = server if trial["direction"] == "upload" else read_events(log_state(lab, client), name)
        increments = [e["verified_bytes"] for e in events
                      if e["kind"] == "confirmed" and e["client"] == client and e["transfer"] == transfer]
        base[(client, transfer)] = max(increments, default=0)
    return base


def assets(lab, case, trials, folder, archive_inputs):
    logs = {"server": log_state(lab)}
    for trial in trials:
        client = trial["client"]
        logs[client] = log_state(lab, client)
    report = folder / "diagnostic.json"
    trial_path = folder / "trials.json"
    cmd = [str(lab.host_client), "report", "--experiment", case, "--output", str(report), "--plan", str(trial_path)]
    window = folder / "restoration.json"
    if window.is_file():
        cmd.extend(("--restoration", str(window)))
        archive_inputs["restoration.json"] = window
    for label, state in logs.items():
        if (state / "events").is_dir():
            path = folder / f"{label}-events.jsonl"
            subprocess.run([str(lab.host_client), "logs", "--state", str(state), "--experiment", case,
                            "--output", str(path)], check=True, timeout=30)
            cmd.extend(("--log", str(path)))
            archive_inputs[f"logs/{label}.jsonl"] = path
    subprocess.run(cmd, check=True, timeout=30)
    archive_inputs["report.json"] = report
    return json.loads(report.read_text())


class Samples:
    def __init__(self, lab):
        self.lab, self.values, self.missed = lab, [], 0
        self.stop = threading.Event()
        self.thread = threading.Thread(target=self.sample, daemon=True)

    def sample(self):
        while not self.stop.is_set():
            try:
                self.values.append(self.lab.sample())
            except (subprocess.SubprocessError, ValueError, OSError, RuntimeError):
                self.missed += 1
            self.stop.wait(0.7)

    def __enter__(self):
        self.thread.start()
        return self

    def __exit__(self, *_):
        self.stop.set()
        self.thread.join(timeout=32)


def overlap(lab, name, trials):
    starts, ends, series = [], [], []
    for trial in trials:
        client, transfer = trial["client"], trial["id"]
        state = log_state(lab, client if trial["direction"] == "download" else None)
        checkpoints = [e["wall_ms"] for e in read_events(state, name)
                       if e["client"] == client and e["transfer"] == transfer and e["kind"] == "confirmed"]
        if not checkpoints:
            return 0
        starts.append(min(checkpoints))
        ends.append(max(checkpoints))
        series.append(checkpoints)
    beginning, end = max(starts), min(ends)
    return end - beginning if end > beginning and all(any(beginning <= t <= end for t in s) for s in series) else 0


def wait_live(lab, case, trials, jobs):
    def ready():
        if any(job.poll() is not None for job in jobs.values()):
            raise RuntimeError("A client ended before showing concurrent progress")
        positions = progress(lab, case, trials)
        if all(0 < position < lab.args.bytes for position in positions.values()):
            return positions
        return None
    return wait_for(ready, 80, "every client to have a partial verified fixture")


def restart_client(lab, case, trials, jobs, folder, positions):
    selected = trials[len(trials)//2]
    node = selected["client"]
    lab.signal(node, "client.pid")
    jobs[node].wait(timeout=8)
    if jobs[node].returncode == 0:
        raise RuntimeError("The chosen client completed before its restart")
    others = {key: val for key, val in positions.items() if key[0] != node}
    if others:
        def advanced():
            current = progress(lab, case, trials)
            return all(current[key] > value for key, value in others.items())
        wait_for(advanced, 15, "the other clients to advance during the restart")
    jobs[node] = start_process(lab, case, selected, folder)
    return len(others)


def induce(lab, setup, run_id, case, trials, jobs, folder, positions):
    condition = trials[0]["condition"]
    notes = {}
    if condition == "path-loss":
        lab.fixture_fault("unavailable", trials[0]["primary"])
        notes["transition"] = "primary fixture returned unavailable"
    elif condition == "client-restart":
        notes["other_clients_progressed"] = restart_client(lab, case, trials, jobs, folder, positions)
    elif condition in {"server-restart", "both-restart"}:
        lab.signal(SERVER, "server.pid")
        if condition == "both-restart":
            for trial in trials:
                lab.signal(trial["client"], "client.pid")
                jobs[trial["client"]].wait(timeout=8)
        time.sleep(0.75)
        lab.start_server()
        if condition == "both-restart":
            for trial in trials:
                jobs[trial["client"]] = start_process(lab, case, trial, folder)
    elif condition in ROUTED_CONDITIONS:
        applied = lab.step(run_id, "baseline", "apply", "experiment")
        notes["applied_revision"] = applied["revision"]
        if condition == "dns":
            response = lab.exec(trials[0]["client"], "/opt/colt/colt-client", "check", "--profile",
                                "/colt-state/client.colt", "--state", "/colt-state", "--experiment", case)
            notes["dns_during_transfer"] = json.loads(response.stdout)
            dns = next(item for item in notes["dns_during_transfer"] if item["method"] == "lab-dns")
            if dns["outcome"] != "failed":
                raise RuntimeError("The simulator DNS condition did not interrupt the lab lookup")
        elif condition in {"http", "https", "bandwidth"}:
            notes["scope"] = "Existing simulator fixture; COLT file port serves as a control"
        if condition in {"regional", "shutdown", "ip"}:
            # After application, give clients time to observe the interruption
            # with their own timers before restoring the routes.
            time.sleep(0.9)
            target = trials[0]["client"]
            if lab.curl(target, setup):
                raise RuntimeError("The routed outage did not interrupt the affected client")
            restored = lab.step(run_id, "experiment", "restore", "recovery")
            notes["restored_revision"] = restored["revision"]
            acks = [ack for ack in lab.api("status")["acks"]
                    if ack["revision"] == restored["revision"] and not ack.get("error")]
            if acks:
                window = {"earliest_ms": restored["requested_ms"],
                          "latest_ms": max(ack["time_ms"] for ack in acks)}
                write_json(folder / "restoration.json", window)
                notes["restoration_timing"] = "Bounded by the simulator request and node acknowledgments"
    return notes


def check_results(lab, case, trials, folder):
    digests = set()
    for trial in trials:
        result = json.loads((folder / (trial["id"] + ".stdout")).read_text())
        if not result["completed"] or result["verified"] != lab.args.bytes:
            raise RuntimeError("A client did not report complete verified delivery")
        client = trial["client"]
        state = lab.server if trial["direction"] == "upload" else lab.work / "clients" / client
        received = state / "files" / client / case / trial["id"] / "fixture.bin"
        if received.stat().st_size != lab.args.bytes or file_digest(received) != result["digest"]:
            raise RuntimeError("The received fixture does not match the CLI verification")
        digests.add(result["digest"])
    if len(digests) != len(trials):
        raise RuntimeError("Multiple clients returned the same synthetic fixture")


def archive_case(lab, case, trials, folder, run_id, resources):
    bundle = folder / "simulator.zip"
    recording = lab.capture_end(run_id, bundle)
    resources["capture"] = {
        "status": recording["run"]["status"], "files": len(recording["captures"]),
        "bytes": sum(c["bytes"] for c in recording["captures"]),
        "recorders": len(recording["recorders"]),
        "kernel_drops": sum((r.get("kernel_drops") or 0) for r in recording["recorders"]),
    }
    write_json(folder / "resources.json", resources)
    inputs = {"simulator.zip": bundle, "trials.json": folder / "trials.json", "resources.json": folder / "resources.json"}
    diagnostic = assets(lab, case, trials, folder, inputs)
    archive = lab.archive_case(case, inputs)
    if resources["capture"]["status"] == "complete":
        lab.api("remove", {"run": run_id})
        bundle.unlink()
    return diagnostic, archive, resources["capture"]


def run_case(lab, setup, label, trials):
    case_dir = lab.work / "cases" / label
    marker = case_dir / "result.json"
    if marker.is_file():
        return json.loads(marker.read_text())
    case_dir.mkdir(parents=True, mode=0o700, exist_ok=True)
    number = 1 + sum(path.name.startswith("attempt-") for path in case_dir.iterdir())
    folder = case_dir / f"attempt-{number:03}"
    folder.mkdir(mode=0o700)
    case = f"{label}-a{number}"
    write_json(folder / "trials.json", {"experiment": case, "repetitions": 1, "trials": trials})
    clients = [trial["client"] for trial in trials]
    condition, direction = trials[0]["condition"], trials[0]["direction"]
    standalone = lab.curl(clients[0], setup)
    if not standalone:
        raise RuntimeError("The independent curl check failed before the case")
    run_id = lab.capture_start(condition, clients, lab.args.capture_seconds)
    jobs = {}
    resources = {"setup": setup, "condition": condition, "direction": direction,
                 "curl_independent": standalone}
    application_error = None
    try:
        with Samples(lab) as samples:
            for trial in trials:
                jobs[trial["client"]] = start_process(lab, case, trial, folder)
            positions = wait_live(lab, case, trials, jobs)
            resources["curl_during_transfer"] = lab.curl(clients[0], setup)
            resources["condition_observation"] = induce(lab, setup, run_id, case, trials, jobs, folder, positions)
            for client, job in jobs.items():
                status = job.wait(timeout=min(180, lab.args.capture_seconds + 30))
                if status:
                    raise RuntimeError(f"COLT client {client} stopped with exit code {status}")
            check_results(lab, case, trials, folder)
            resources["overlap_ms"] = overlap(lab, case, trials)
            if resources["overlap_ms"] <= 0:
                raise RuntimeError("Concurrent verified progress was not demonstrated")
    except (Exception, KeyboardInterrupt) as error:
        application_error = error
    finally:
        for client, job in jobs.items():
            if job.poll() is None:
                lab.signal(client, "client.pid", "TERM")
        lab.fixture_fault("ready")
    resources["samples"], resources["missed_samples"] = samples.values, samples.missed
    if not samples.values:
        application_error = application_error or RuntimeError("No Docker resource samples were collected")
    diagnostic, archive, recording = archive_case(lab, case, trials, folder, run_id, resources)
    summary = diagnostic["summary"]
    if application_error:
        raise application_error
    if summary["verified"] != len(trials) or recording["status"] != "complete":
        raise RuntimeError("The file or recording results are incomplete")
    if condition == "path-loss":
        switched = sum(any(event["from_method"] == row["primary"] and event["to_method"] == row["alternate"]
                           for event in row["recoveries"]) for row in diagnostic["transfers"])
        if switched != len(trials):
            raise RuntimeError("A planned primary-to-alternate recovery was missing")
    result = {
        "case": label, "condition": condition, "direction": direction, "clients": len(trials),
        "overlap_ms": resources["overlap_ms"], "diagnostic": str(folder / "diagnostic.json"),
        "archive": archive.name, "capture": recording, "metrics": summary,
        "max_memory_mib_sampled": max(v["memory_mib"] for v in samples.values),
        "max_cpu_cores_sampled": max(v["cpu_cores"] for v in samples.values),
        "samples": len(samples.values), "missed_samples": samples.missed,
    }
    write_json(marker, result)
    print(json.dumps({k: v for k, v in result.items() if k != "diagnostic"}), flush=True)
    return result


def trials_for_verify(clients, conditions=None):
    if conditions is not None and set(conditions) - {row[0] for row in ACCEPTANCE}:
        raise ValueError("Choose conditions present in the acceptance suite")
    result = []
    for index, (condition, direction, first, second) in enumerate(ACCEPTANCE, 1):
        if conditions is not None and condition not in conditions:
            continue
        group = [{"id": f"client-file-{n:03}", "client": client, "condition": condition,
                  "direction": direction, "primary": first, "alternate": second}
                 for n, client in enumerate(clients, 1)]
        result.append((f"{index:02}-{condition}-{direction}", group))
    return result


def trials_for_matrix(lab, setup):
    args = lab.args
    clients = args.matrix_clients.split(",") if args.matrix_clients else setup["clients"]
    if set(clients) - set(setup["clients"]):
        raise ValueError("Select matrix clients from the enrolled clients")
    plan = json.loads(capture([str(lab.host_client), "matrix", "--experiment", args.experiment,
                               "--clients", ",".join(clients), "--conditions", args.conditions or "path-loss",
                               "--trials", str(args.trials)]))
    count = len(clients)
    for index, start in enumerate(range(0, len(plan["trials"]), count), 1):
        group = plan["trials"][start:start + count]
        yield f"{index:04}-{group[0]['condition']}-{group[0]['direction']}", group


def run_suite(lab):
    args = lab.args
    _, planned = lab.render()
    disk_estimate = estimated_case(args, planned)
    if disk_estimate["working_capture_mib"] > args.recording_mib:
        raise ValueError("This case exceeds the working capture estimate. Reduce fixture size or increase the recording allowance.")
    setup = lab.start()
    cases = (trials_for_verify(setup["clients"], args.conditions.split(",") if args.conditions else None)
             if args.operation == "verify" else list(trials_for_matrix(lab, setup)))
    roster = {client["name"]: client for client in lab.api("topology")["clients"]}
    for _, group in cases:
        for trial in group:
            metadata = roster[trial["client"]]
            trial["provider"] = metadata.get("provider_id") or ""
            trial["location"] = metadata["location"]
    suite_file = lab.work / (args.experiment + "-suite.json")
    suite = {"setup": setup, "bytes": args.bytes, "pace_ms": args.pace_ms, "cases": cases}
    try:
        if suite_file.is_file():
            prior = json.loads(suite_file.read_text())
            if prior != json.loads(json.dumps(suite)):
                raise ValueError("This experiment has a different saved trial plan. Choose a new experiment label.")
        else:
            write_json(suite_file, suite)
        if args.operation == "verify":
            checks = lab.docker("config", "--services")
            for node in capture(checks).splitlines():
                lab.exec(node, "python", "-m", "lab", "verify", node)
            print(json.dumps({"isolated_containers": setup["containers"]}), flush=True)
        print(json.dumps({"scheduled_cases": len(cases), "scheduled_trials": sum(len(group) for _, group in cases),
                          "case_estimate": disk_estimate}), flush=True)
        measurements = []
        for label, group in cases:
            measurements.append(run_case(lab, setup, args.experiment + "-" + label, group))
            progress = {"setup": setup, "bytes": args.bytes, "pace_ms": args.pace_ms, "measurements": measurements}
            write_json(lab.work / "measurements" / (args.experiment + ".json"), progress)
            write_json(lab.work / "verification.json", progress)
        save_summary(lab.work, args.experiment)
    finally:
        if not args.keep:
            lab.stop()


def main():
    args = arguments()
    lab = Simulator(args)
    if args.operation == "preview":
        preview(lab)
    elif args.operation == "start":
        print(json.dumps(lab.start(), indent=2))
    elif args.operation == "stop":
        lab.stop()
    elif args.operation == "summary":
        print(json.dumps(save_summary(lab.work, args.experiment), indent=2))
    else:
        run_suite(lab)


if __name__ == "__main__":
    os.umask(0o077)
    try:
        main()
    except (RuntimeError, OSError, ValueError, subprocess.SubprocessError) as error:
        raise SystemExit(str(error)) from error
