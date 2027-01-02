"""Verify authenticated per-method payloads and active fallback in a fresh simulator."""

import json
import os
import shutil
import subprocess
import sys
import time
from pathlib import Path

from colt_lab import arguments
from simulator import MIB, Simulator, SERVER, wait_for, write_json

SERVER_BIN = "/opt/colt/colt-server"
CLIENT_BIN = "/opt/colt/colt-client"
PRIVATE = "/colt-state"
PORT = 49200


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class DeviceSimulator(Simulator):
    def render(self):
        config, setup = super().render()
        nodes = config["services"]
        client = nodes[setup["clients"][0]]
        client["devices"] = ["/dev/net/tun:/dev/net/tun"]
        # Share the fixed CPU budget with the two live protocol engines.
        # The controller is only collecting observations in this experiment.
        if nodes["controller"]["cpus"] >= 0.60:
            nodes["controller"]["cpus"] = round(nodes["controller"]["cpus"] - 0.32, 4)
            for node in (client, nodes[SERVER]):
                node["cpus"] = round(node["cpus"] + 0.16, 4)
        setup["device_test_cpu"] = {"controller": nodes["controller"]["cpus"],
                                    "client": client["cpus"], "server": nodes[SERVER]["cpus"]}
        # A long run keeps several protocol sessions open. Keep headroom for
        # these sessions without raising the total across all 18 containers.
        if int(nodes["controller"]["mem_limit"]) >= 168 * MIB:
            for node, change in ((nodes["controller"], -80), (client, 40), (nodes[SERVER], 40)):
                limit = str(int(node["mem_limit"]) + change * MIB)
                node["mem_limit"] = node["memswap_limit"] = limit
            setup["device_test_memory_mib"] = {
                name: int(node["mem_limit"]) // MIB for name, node in (
                    ("controller", nodes["controller"]), ("client", client), ("server", nodes[SERVER]))
            }
        return config, setup


def walk_routes(lab, client, methods, target, selection, rule, transfer):
    """Keep the original VPN running and remove its listeners in profile order."""
    specs = json.loads(lab.exec(SERVER, SERVER_BIN, "vpn", "methods").stdout)
    caps = {s["id"]: s["payloads"] for s in specs if s["id"] != "bale"}
    require(list(caps) == [r["id"] for r in methods], "Gateway and profile disagree")
    # The UDP target is reachable only through the tunnel, just like HTTPS.
    lab.exec(SERVER, "python3", "-c", """
import socket, sys
with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
    sock.bind((sys.argv[1], 18445))
    while True:
        body, peer = sock.recvfrom(1024)
        if len(body) == 512:
            sock.sendto(body, peer)
""", target, detach=True)

    def datagram():
        return lab.exec(client, "python3", "-c", """
import os, socket, sys
with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
    sock.settimeout(2)
    sock.connect((sys.argv[1], 18445))
    payload = os.urandom(512)
    sock.send(payload)
    sys.exit(0 if sock.recv(1024) == payload else 1)
""", target, check=False).returncode == 0

    rows = []
    start = time.monotonic()
    for index in range(len(methods) + 1):
        def first(network):
            return next((r["id"] for r in methods[index:] if network in caps[r["id"]]), "offline")
        tcp, udp = first("tcp"), first("udp")
        expected = f"TCP {tcp} · UDP {udp}"
        wait_for(lambda: selection() == expected, 50, expected)
        elapsed = round(1000 * (time.monotonic() - start))
        for protocol, route, send in (("tcp", tcp, transfer), ("udp", udp, datagram)):
            if route == "offline":
                require(not send(), f"Unexpected {protocol} reply with no remaining route")
            else:
                wait_for(send, 10, f"independent {protocol} response through {route}")
        require(selection() == expected, "Route changed during application check")
        rows.append(dict(tcp=tcp, udp=udp, observed_ms=elapsed))
        print("fallback", index, rows[-1], flush=True)
        write_json(lab.work / "route-walk.json", rows)
        if index < len(methods):
            start = time.monotonic()
            for network in ("tcp", "udp"):
                rule(True, network, str(methods[index]["port"]))

    def all_observed():
        snapshot = lab.exec(SERVER, SERVER_BIN, "stats", "--vpn", "--state", PRIVATE + "/multi", "--json")
        counters = json.loads(snapshot.stdout)["clients"]["trial"]
        counts = {row["method"]: row for row in counters}
        if all(counts[m][n + "_flows"] > 0 for m in caps for n in caps[m]):
            return counters

    write_json(lab.work / "walk-counters.json", wait_for(all_observed, 10, "all server flow counters"))


def verify(lab, setup, device=False, walk=False):
    client = setup["clients"][0]
    state = lab.work / "clients" / client
    gateway = setup["server"]
    target = gateway
    if device:
        # A separate address only present on the server. Routing the gateway's
        # own address would hit the outer socket exclusion and give a false pass.
        target = lab.prefix + ".210.99"
        # The base lab installs specific prefixes only. Give the disposable
        # client a default via that same provider for interface detection.
        route = lab.exec(client, "ip", "-j", "route", "get", gateway)
        provider = json.loads(route.stdout)[0]
        require(provider["dev"] == "data", "Unexpected client data interface")
        if not lab.exec(client, "ip", "route", "show", "default").stdout.strip():
            lab.exec(client, "ip", "route", "add", "default", "via", provider["gateway"], "dev", "data")
        lab.exec(SERVER, "ip", "addr", "add", target + "/32", "dev", "lo")
        lab.exec(SERVER, "iptables", "-t", "nat", "-I", "OUTPUT", "-d", target, "-p", "tcp",
                 "--dport", "18443", "-j", "DNAT", "--to-destination", gateway)
        lab.exec(client, "iptables", "-I", "OUTPUT", "-o", "data", "-d", target, "-j", "DROP")
    memory = "64MiB" if "device_test_memory_mib" in setup else "32MiB"
    env = ("env", "GOMEMLIMIT=" + memory, "GOMAXPROCS=1")
    def admin(op, *args):
        return lab.exec(SERVER, *env, SERVER_BIN, "vpn", op, "--state", PRIVATE + "/multi", *args)

    # This fixture removes listener ports. The separate LiveKit integration
    # suite interrupts meeting participants and does not use a listener.
    catalog = json.loads(lab.exec(SERVER, SERVER_BIN, "vpn", "methods").stdout)
    listeners = ",".join(s["id"] for s in catalog if s["id"] != "bale")
    admin("init", "--methods", listeners, "--endpoint", f"{gateway}:{PORT}",
          "--dns", setup["dns"], "--allow", f"{target}/32")
    admin("enroll", "--client", "trial", "--output", PRIVATE + "/trial.colt")
    profile = state / "trial.colt"
    shutil.copyfile(lab.server / "trial.colt", profile)
    profile.chmod(0o600)
    methods = json.loads(profile.read_text())["methods"]
    expected = [r["id"] for r in methods]
    require(expected[0:2] == ["wireguard", "openvpn-tcp"], "Unexpected initial route order")
    lab.exec(SERVER, *env, "sh", "-ec",
             'exec /opt/colt/colt-server vpn serve '
             '--state /colt-state/multi >/colt-state/gateway.log 2>&1', detach=True)
    ready = lab.server / "gateway.log"
    wait_for(lambda: ready.exists() and "Ready:" in ready.read_text(), 20, "gateway listeners")

    def test(name):
        run = subprocess.run(lab.docker("exec", "-T", client, *env, CLIENT_BIN, "test-all-methods",
                                        "--profile", PRIVATE + "/trial.colt"), capture_output=True,
                             text=True, timeout=300)
        if not run.stdout:
            raise RuntimeError(f"test process ended with status {run.returncode}")
        result = json.loads(run.stdout)
        write_json(lab.work / (name + ".json"), result)
        require([x["method"] for x in result["results"]] == expected, "Missing or misordered check")
        failures = [x["method"] for x in result["results"] if x["outcome"] != "passed"]
        print(name, result["passed"], "verified, failed or skipped", failures, flush=True)
        require(run.returncode == int(bool(failures)), "Incorrect diagnostic exit code")
        return failures

    def rule(add, network, ports):
        lab.exec(client, "iptables", "-I" if add else "-D", "OUTPUT", "-d", gateway,
                 "-p", network, "--dport", ports, "-j", "DROP")

    require(not test("method-results"), "Initial checks failed")
    rule(True, "udp", str(PORT))
    require(test("one-failure") == ["wireguard"], "A backup concealed a primary failure")
    rule(False, "udp", str(PORT))
    live = state / "active.log"
    option = "" if device else "--local-port 19080"
    lab.exec(client, *env, "sh", "-ec",
             'exec /opt/colt/colt-client connect '
             f'--profile /colt-state/trial.colt {option} >/colt-state/active.log 2>/colt-state/engine.log', detach=True)

    def selection():
        return (live.read_text().splitlines() or [""])[-1] if live.exists() else ""

    via = ["--noproxy", "*", "--connect-to", f"{gateway}:18443:{target}:18443"] if device else [
        "--noproxy", "", "--socks5", "127.0.0.1:19080"]
    fetch = ["curl", "--disable", *via, "--silent", "--fail", "--max-time", "3",
             "--cacert", PRIVATE + "/fixture-ca.pem", f"https://{gateway}:18443/v1/health"]

    def transfer():
        return lab.exec(client, *fetch, check=False).returncode == 0

    events = []
    def verify_state(name, want, up, start):
        def reached():
            parts = selection().split()
            if len(parts) != 5:
                return False
            if want is None:
                return parts[1] in expected and parts[4] in expected
            return parts[1] == want and parts[4] == want
        wait_for(reached, 55, name)
        selected = selection()
        if up:
            wait_for(transfer, 10, "independent HTTPS reply after " + name)
        else:
            require(not transfer(), "Traffic escaped during full outage")
        events.append({"phase": name, "selection": selected, "https_verified": up,
                       "elapsed_ms": round((time.monotonic() - start) * 1000)})
        print(events[-1], flush=True)

    verify_state("healthy", "wireguard", True, time.monotonic())
    if walk:
        return walk_routes(lab, client, methods, target, selection, rule, transfer)
    # Measure inside the client. A pair of Compose exec calls alone can add
    # more than a second on Docker Desktop.
    lost = subprocess.run(lab.docker("exec", "-T", client, "python3", "-c", """
import json, subprocess, sys, time
from pathlib import Path
start = time.monotonic()
backups = set(json.loads(sys.argv[3])) - {"wireguard"}
subprocess.run(["iptables", "-I", "OUTPUT", "-d", sys.argv[1], "-p", "udp",
                "--dport", sys.argv[2], "-j", "DROP"], check=True)
while time.monotonic() - start < 14:
    last = (Path('/colt-state/active.log').read_text().splitlines() or [""])[-1]
    parts = last.split()
    if len(parts) == 5 and parts[1] in backups and parts[4] in backups:
        selected = round(1000 * (time.monotonic() - start))
        if subprocess.run(sys.argv[4:], stdout=subprocess.DEVNULL).returncode == 0:
            print(json.dumps(dict(phase='lost-primary', selection=last, https_verified=True,
                                  selected_ms=selected, elapsed_ms=round(1000 * (time.monotonic() - start)))))
            break
    time.sleep(0.02)
else:
    raise SystemExit('No verified fallback in the client')
""", gateway, str(PORT), json.dumps(expected), *fetch), text=True, capture_output=True, timeout=40)
    require(lost.returncode == 0, "No verified backup connection after dropping WireGuard")
    events.append(json.loads(lost.stdout))
    print(events[-1], flush=True)
    all_ports = f"{PORT}:{PORT + len(methods) - 1}"
    start = time.monotonic()
    for network in ("tcp", "udp"):
        rule(True, network, all_ports)
    verify_state("lost-all", "offline", False, start)
    start = time.monotonic()
    for network in ("tcp", "udp"):
        rule(False, network, all_ports)
    rule(False, "udp", str(PORT))
    verify_state("restored", None, True, start)
    write_json(lab.work / "fallback.json", events)
    def observed():
        snapshot = lab.exec(SERVER, SERVER_BIN, "stats", "--vpn", "--state", PRIVATE + "/multi", "--json")
        rows = json.loads(snapshot.stdout)["clients"]["trial"]
        flows = {row["method"]: row["tcp_flows"] for row in rows}
        if flows.get("wireguard") and flows.get(events[1]["selection"].split()[1]):
            return rows
    counts = wait_for(observed, 8, "server confirmation of both application flows")
    require(len(counts) == len(expected), "Missing server route counters")
    write_json(lab.work / "counters.json", counts)


def main():
    os.umask(0o077)
    walk = "--walk" in sys.argv
    if walk:
        sys.argv.remove("--walk")
    device = "--device" in sys.argv
    if device:
        sys.argv.remove("--device")
    if walk and not device:
        raise ValueError("--walk requires --device")
    sys.argv.insert(1, "verify")
    args = arguments()
    if args.project == "colt-lab" or args.work.exists():
        raise ValueError("Choose a fresh --work directory and a dedicated --project colt-... name")
    lab = DeviceSimulator(args) if device else Simulator(args)
    if subprocess.check_output(["docker", "ps", "-aq", "--filter",
                                "label=com.docker.compose.project=" + args.project]).strip():
        raise ValueError("Project already exists")
    try:
        verify(lab, lab.start(), device, walk)
    finally:
        if not args.keep:
            lab.stop()


if __name__ == "__main__":
    main()
