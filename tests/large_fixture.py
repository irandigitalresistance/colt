"""Check receiver restart recovery for a 100 MB lab file in each direction."""

import json
import subprocess
import tempfile
import time
from pathlib import Path

CLIENT = "/colt/colt-client"
SERVER = "/colt/colt-server"


def wait_for(predicate, seconds=30):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if result := predicate():
            return result
        time.sleep(0.01)
    raise RuntimeError("The fixture did not reach its expected checkpoint")


def ready(log):
    return log.is_file() and "COLT lab server ready" in log.read_text()


def launch_server(root, log):
    log.write_text("")
    with log.open("a") as stream:
        process = subprocess.Popen([SERVER, "serve", "--state", str(root)], stdout=stream, stderr=subprocess.STDOUT)
    wait_for(lambda: ready(log), 10)
    return process


def read_progress(path):
    if path.is_file():
        return json.loads(path.read_text())["verified"]
    return 0


def main():
    with tempfile.TemporaryDirectory(prefix="colt-large-") as work:
        work = Path(work)
        server, client, profiles = work / "server", work / "client", work / "profiles"
        output = work / "server.log"
        subprocess.run([SERVER, "init", "--state", str(server)], check=True)
        subprocess.run([SERVER, "profiles", "--state", str(server), "--out", str(profiles),
                        "--clients", "receiver-test"], check=True, stdout=subprocess.DEVNULL)
        service = launch_server(server, output)
        try:
            for direction in ("upload", "download"):
                receiver = server if direction == "upload" else client
                record = receiver / "files" / "receiver-test" / "large" / direction / "record.json"
                cmd = [CLIENT, "run", "--profile", str(profiles / "receiver-test.colt"), "--state", str(client),
                       "--experiment", "large", "--id", direction, "--direction", direction,
                       "--condition", "server-restart" if direction == "upload" else "client-restart",
                       "--bytes", "100000000", "--pace", "2ms", "--deadline", "90s"]
                transfer = subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                try:
                    checkpoint = wait_for(lambda: (n if (n := read_progress(record)) >= 60000000 else 0))
                    if checkpoint >= 100000000:
                        raise RuntimeError("The transfer completed before the intended restart")
                    if direction == "upload":
                        service.kill()
                        service.wait(timeout=6)
                        service = launch_server(server, output)
                    else:
                        transfer.kill()
                        transfer.wait(timeout=6)
                        transfer = subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                    stdout, stderr = transfer.communicate(timeout=90)
                    if transfer.returncode:
                        raise RuntimeError(stderr)
                    result = json.loads(stdout)
                    if not result["completed"] or result["verified"] != 100000000 or result["attempts"] < 2:
                        raise RuntimeError("The receiver did not complete verification after restart")
                    print(json.dumps({"direction": direction, "checkpoint": checkpoint,
                                      "verified": result["verified"], "attempts": result["attempts"]}), flush=True)
                finally:
                    if transfer.poll() is None:
                        transfer.kill()
                        transfer.wait()
        finally:
            if service.poll() is None:
                service.terminate()
                service.wait(timeout=8)


if __name__ == "__main__":
    main()
