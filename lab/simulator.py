"""Run COLT in its own local instance of the simulator."""

import hashlib
import ipaddress
import json
import os
import platform
import re
import shutil
import subprocess
import time
import urllib.error
import urllib.request
from decimal import Decimal
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
MIB = 1024 * 1024
SERVER = "allowed-web"
CLIENT_NAME = re.compile(r"client-[a-z0-9-]+$")
LABEL = re.compile(r"[a-z0-9][a-z0-9-]{0,62}$")
ROUTED_CONDITIONS = {"dns", "ip", "http", "https", "regional", "shutdown", "bandwidth", "loss", "latency"}
HOST_MACHINE = {"arm64": "arm64", "aarch64": "arm64", "x86_64": "amd64", "amd64": "amd64"}


def capture(args, timeout=30, **kwargs):
    return subprocess.check_output(args, text=True, timeout=timeout, **kwargs).strip()


def write_json(path, data):
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    temporary = path.with_suffix(".tmp")
    with temporary.open("w") as stream:
        json.dump(data, stream, indent=2)
        stream.write("\n")
        stream.flush()
        os.fsync(stream.fileno())
    temporary.chmod(0o600)
    temporary.replace(path)


def wait_for(predicate, seconds, description):
    until = time.monotonic() + seconds
    while time.monotonic() < until:
        result = predicate()
        if result:
            return result
        time.sleep(0.10)
    raise RuntimeError(f"Timed out waiting for {description}")


def mount(source, target, read_only=False):
    return {
        "type": "bind", "source": str(source), "target": target,
        "read_only": read_only, "bind": {"create_host_path": False},
    }


def network_prefix(value):
    parts = value.split(".")
    if len(parts) != 2 or parts[0] != "10" or not parts[1].isdigit():
        raise ValueError("Choose a private prefix such as 10.232")
    test = ipaddress.IPv4Network(f"{value}.0.0/16")
    return str(test.network_address).rsplit(".", 2)[0]


def default_clients():
    return [f"client-{slot}-{region}" for slot in "abc" for region in ("north", "central", "south")]


class Simulator:
    def __init__(self, args):
        self.args = args
        self.project = args.project
        if not LABEL.fullmatch(self.project) or not self.project.startswith("colt-"):
            raise ValueError("Use a local Compose project name beginning with colt-")
        self.work = args.work.resolve()
        self.prefix = network_prefix(args.prefix)
        self.compose_path = self.work / "compose.json"
        self.run_context = self.work / "setup.json"
        self.base = ""
        self.root = args.simulator.resolve()
        self.server = self.work / "server"
        self.recordings = self.work / "simulator"
        self.archive = (args.archive or self.work / "archive").resolve()
        machine = HOST_MACHINE.get(platform.machine())
        local_os = platform.system().lower()
        if not machine or local_os not in {"darwin", "linux"}:
            raise ValueError("Use a local Linux or macOS development environment")
        self.host_client = ROOT / "build" / local_os / machine / "colt-client"
        self.host_server = ROOT / "build" / local_os / machine / "colt-server"

    def docker(self, *args):
        return ["docker", "compose", "--project-name", self.project, "--file", str(self.compose_path), *args]

    def render(self):
        source = (self.args.compose or self.root / "compose.yaml").resolve()
        env = os.environ | {"LAB_DATA_DIR": str(self.recordings), "LAB_PORT": "0"}
        config = json.loads(capture([
            "docker", "compose", "--project-name", self.project, "--file", str(source),
            "config", "--format", "json",
        ], env=env))
        services = config["services"]
        old_address = services[SERVER]["networks"]["outside-allowed"]["ipv4_address"]
        previous = old_address.rsplit(".", 2)[0]
        if not old_address.startswith("10.") or not old_address.endswith(".210.3"):
            raise ValueError("The base Compose file does not use the expected simulator topology")
        candidates = sorted(name for name in services if CLIENT_NAME.fullmatch(name))
        selected = self.args.clients.split(",") if self.args.clients else default_clients()
        if not selected or len(selected) != len(set(selected)) or set(selected) - set(candidates):
            raise ValueError("Select distinct client services available in the simulator configuration")
        for network in config["networks"].values():
            for subnet in network.get("ipam", {}).get("config", []):
                subnet["subnet"] = replace_prefix(subnet["subnet"], previous, self.prefix)
        arch = capture(["docker", "info", "--format", "{{.Architecture}}"])
        binaries = ROOT / "build" / "linux" / HOST_MACHINE[arch]
        self.binaries = {name: binaries / name for name in ("colt-client", "colt-server")}
        hashes = {name: file_digest(path) for name, path in self.binaries.items() if path.is_file()}
        endpoints = {SERVER: ("colt-server", self.server)}
        endpoints.update({name: ("colt-client", self.work / "clients" / name) for name in selected})
        for name, service in services.items():
            service["environment"] = service.get("environment", {}) | {"LAB_PREFIX": self.prefix}
            service["image"] = self.args.image
            service.pop("build", None)
            for net in (service.get("networks") or {}).values():
                if net and "ipv4_address" in net:
                    net["ipv4_address"] = replace_prefix(net["ipv4_address"], previous, self.prefix)
            if name in endpoints:
                binary, state = endpoints[name]
                service["volumes"] = service.get("volumes", []) + [
                    mount(self.work / "bin" / binary, "/opt/colt", read_only=True),
                    mount(state, "/colt-state"),
                ]
            if name != "controller" and service.get("ports"):
                raise ValueError("The lab data plane must not publish host ports")
        controller = services["controller"]
        controller["ports"] = [{"target": 8080, "published": "0", "protocol": "tcp", "host_ip": "127.0.0.1"}]
        controller["environment"]["LAB_RECORDING_MIB"] = str(self.args.recording_mib)
        if self.args.server_mib:
            services[SERVER]["mem_limit"] = self.args.server_mib * MIB
            services[SERVER]["memswap_limit"] = self.args.server_mib * MIB
        if self.args.server_cpu:
            services[SERVER]["cpus"] = self.args.server_cpu
        cpu = sum(Decimal(str(item["cpus"])) for item in services.values())
        memory = sum(int(item["mem_limit"]) for item in services.values()) / MIB
        setup = {
            "clients": selected, "containers": len(services), "prefix": self.prefix,
            "binary_sha256": hashes,
            "server": self.prefix + ".210.3", "dns": self.prefix + ".201.10",
            "allocated_memory_mib": memory, "allocated_cpu_cores": float(cpu),
            "memory_limit_mib": self.args.memory_mib, "cpu_limit_cores": self.args.cpu_cores,
            "recording_mib": self.args.recording_mib,
            "fits": memory <= self.args.memory_mib and cpu <= Decimal(str(self.args.cpu_cores)),
        }
        return config, setup

    def prepare(self):
        config, setup = self.render()
        if not setup["fits"]:
            raise ValueError(f'Preview requires {setup["allocated_memory_mib"]} MiB and '
                             f'{setup["allocated_cpu_cores"]} cores. Approve explicit limits before starting.')
        if self.run_context.exists():
            if json.loads(self.run_context.read_text()) != setup or json.loads(self.compose_path.read_text()) != config:
                raise ValueError("Use a separate work directory and project for a changed lab configuration")
            return setup
        if self.args.build_simulator:
            subprocess.run([
                "docker", "build", "--target", "lab", "--tag", self.args.image, str(self.root),
            ], check=True, timeout=1200)
        if self.args.roster and not self.args.roster.is_file():
            raise ValueError("The selected simulator roster file does not exist")
        for directory in (self.work, self.server, self.recordings, self.archive):
            directory.mkdir(parents=True, exist_ok=True, mode=0o700)
        if self.args.roster:
            roster = json.loads(self.args.roster.read_text())
            if "roster" not in roster:
                raise ValueError("Expected a simulator layout.json with a saved roster")
            write_json(self.recordings / "layout.json", {"roster": roster["roster"], "requests": []})
        for name in setup["clients"]:
            (self.work / "clients" / name).mkdir(parents=True, exist_ok=True, mode=0o700)
        for name, path in self.binaries.items():
            if not path.is_file():
                raise ValueError("Build the Linux CLI binaries before starting COLT")
            directory = self.work / "bin" / name
            directory.mkdir(parents=True, mode=0o700, exist_ok=True)
            dest = directory / name
            shutil.copyfile(path, dest)
            dest.chmod(0o755)
            if file_digest(dest) != setup["binary_sha256"][name]:
                raise RuntimeError("The test binary changed while copying it")
        for path in (self.host_server, self.host_client):
            if not path.is_file():
                raise ValueError("Build the local CLI binaries before starting COLT")
        write_json(self.compose_path, config)
        write_json(self.run_context, setup)
        return setup

    def start(self):
        setup = self.prepare()
        subprocess.run(self.docker("up", "--detach", "--no-build", "--pull", "never"), check=True, timeout=180)
        port = capture(self.docker("port", "controller", "8080"))
        if not port.startswith("127.0.0.1:"):
            raise ValueError("Expected a loopback-only simulator dashboard")
        self.base = "http://" + port
        wait_for(lambda: self.ready_nodes(setup), 40, "the simulator nodes")
        if not (self.server / "server.json").exists():
            self.exec(SERVER, "/opt/colt/colt-server", "init", "--state", "/colt-state", "--address", setup["server"],
                      "--dns", setup["dns"])
        self.exec(SERVER, "/opt/colt/colt-server", "profiles", "--state", "/colt-state", "--out", "/colt-state/issued",
                  "--clients", ",".join(setup["clients"]))
        for name in setup["clients"]:
            profile = self.server / "issued" / (name + ".colt")
            state = self.work / "clients" / name
            if (state / "client.colt").exists():
                if (state / "client.colt").read_bytes() != profile.read_bytes():
                    raise RuntimeError("The mounted client profile differs from its issued copy")
            else:
                shutil.copyfile(profile, state / "client.colt")
                (state / "client.colt").chmod(0o600)
            (state / "fixture-ca.pem").write_text(json.loads(profile.read_text())["root_pem"])
        self.start_server()
        wait_for(lambda: self.curl(setup["clients"][0], setup), 22, "the COLT server")
        return setup

    def ready_nodes(self, setup):
        try:
            status = self.api("status")
            return len(status["nodes"]) == setup["containers"] - 1
        except (OSError, ValueError):
            return False

    def exec(self, service, *args, detach=False, check=True):
        prefix = ("exec", "-T", "-d") if detach else ("exec", "-T")
        return subprocess.run(self.docker(*prefix, service, *args),
                              text=True, capture_output=True, timeout=20, check=check)

    def start_server(self):
        check = self.exec(SERVER, "sh", "-ec",
                          'test -s /colt-state/server.pid && kill -0 "$(cat /colt-state/server.pid)"',
                          check=False)
        if check.returncode == 0:
            return
        self.exec(SERVER, "sh", "-ec",
                  'echo "$$" > /colt-state/server.pid; exec env GOMAXPROCS=1 GOMEMLIMIT=12MiB '
                  '/opt/colt/colt-server serve --state /colt-state >> /colt-state/startup.log 2>&1', detach=True)

    def signal(self, name, pid_file, signal="KILL"):
        if pid_file not in {"server.pid", "client.pid"} or signal not in {"KILL", "TERM"}:
            raise ValueError("Invalid COLT process control")
        self.exec(name, "sh", "-ec", 'test -s "$1" && kill -"$2" "$(cat "$1")"', "colt-stop",
                  "/colt-state/" + pid_file, signal, check=False)

    def curl(self, client, setup):
        proc = self.exec(client, "curl", "--disable", "--noproxy", "*", "--silent", "--fail",
                         "--connect-timeout", "0.8", "--max-time", "2", "--cacert", "/colt-state/fixture-ca.pem",
                         "--output", "/dev/null", f'https://{setup["server"]}:18443/v1/health', check=False)
        return proc.returncode == 0

    def fixture_fault(self, mode, method="all"):
        self.exec(SERVER, "/opt/colt/colt-server", "fault", "--state", "/colt-state", "--mode", mode, "--method", method)

    def api(self, path, body=None, dest=None):
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(self.base + "/api/" + path, data=data,
                                     headers={"Content-Type": "application/json"})
        try:
            with opener.open(req, timeout=25) as response:
                if dest:
                    with dest.open("wb") as stream:
                        shutil.copyfileobj(response, stream)
                    return None
                return json.load(response)
        except urllib.error.HTTPError as error:
            message = error.read(2048).decode(errors="replace")
            raise RuntimeError(f"Simulator request failed ({error.code}): {message}") from error

    def capture_start(self, condition, clients, seconds):
        if condition in ROUTED_CONDITIONS:
            site = "outside" if condition in {"regional", "shutdown"} else "allowed"
            scope = clients[:1] if condition == "regional" else clients
            if condition == "shutdown":
                scope = ["all"]
            body = {"name": "COLT " + condition, "seconds": seconds, "auto": False,
                    "steps": [{"rules": [{"id": condition, "site": site, "clients": scope}]}]}
        else:
            body = {"scenario": "http", "scope": "all", "steady": True, "seconds": seconds}
        run = self.api("runs", body)["run"]
        self.wait_phase(run, "baseline")
        return run

    def wait_phase(self, run, phase):
        def ready():
            context = self.api("status")
            actual = context["state"]
            if actual["run"] != run:
                raise RuntimeError(f"Simulator run stopped before phase {phase}")
            if actual["phase"] == phase and len(context["acks"]) == len(context["nodes"]):
                return actual
            return None
        return wait_for(ready, 25, "all nodes to apply " + phase)

    def step(self, run, before, action, after):
        current = self.wait_phase(run, before)
        self.api("action", {"action": action, "revision": current["revision"], "run": run})
        return self.wait_phase(run, after)

    def capture_end(self, run, dest):
        current = self.api("status")["state"]
        if current["run"] == run and current["phase"] in {"arming", "baseline", "experiment", "recovery"}:
            self.api("action", {"action": "stop", "revision": current["revision"], "run": run})
        wait_for(lambda: self.api("status")["state"]["run"] != run, 28, "capture finalization")
        recording = self.api(f"runs/{run}/manifest")
        self.api(f"runs/{run}/export", dest=dest)
        return recording

    def stop(self):
        if self.compose_path.is_file():
            subprocess.run(self.docker("down", "--volumes", "--timeout", "6"), check=True, timeout=100)

    def archive_case(self, name, include):
        files = []
        for entry, path in include.items():
            if path.is_file():
                files.extend(("--file", f"{entry}={path}"))
        raw = capture([str(self.host_server), "archive", "--directory", str(self.archive),
                       "--experiment", name, "--quota-mib", str(self.args.archive_mib), *files], timeout=900)
        item = json.loads(raw)
        return self.archive / item["archive"]

    def sample(self):
        ids = capture(self.docker("ps", "-q")).splitlines()
        if not ids:
            raise RuntimeError("No project containers to sample")
        records = [json.loads(row) for row in capture(
            ["docker", "stats", "--no-stream", "--format", "{{json .}}", *ids]).splitlines()]
        return {
            "time_ms": round(time.time() * 1000), "containers": len(records),
            "cpu_cores": round(sum(float(row["CPUPerc"].rstrip("%")) for row in records) / 100, 4),
            "memory_mib": round(sum(size_mib(row["MemUsage"].split("/")[0].strip()) for row in records), 2),
        }


def file_digest(path):
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def replace_prefix(value, old, new):
    if not value.startswith(old + "."):
        raise ValueError("Unexpected network outside the simulator range")
    return new + value[len(old):]


def size_mib(value):
    match = re.fullmatch(r"([0-9.]+)\s*(B|KiB|MiB|GiB|kB|MB|GB)", value)
    if not match:
        raise ValueError("Unrecognized Docker memory sample")
    scale = {"B": 1 / MIB, "KiB": 1 / 1024, "MiB": 1, "GiB": 1024,
             "kB": 1000 / MIB, "MB": 1000000 / MIB, "GB": 1000000000 / MIB}
    return float(match[1]) * scale[match[2]]
