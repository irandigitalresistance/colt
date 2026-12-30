"""Check a UI-generated live report without extracting it or printing its contents.

Run against a disposable lab export. Optional --profile checks fixture secrets
and addresses in memory only. --stall requires the intentionally stalled run.
This regression check is not a guarantee of anonymity.
"""

import argparse
import ipaddress
import json
from pathlib import Path
import re
import sys
import zipfile


SECTIONS = {
    "connection": {"service", "tunnel"},
    "network": {"network", "link", "optional"},
    "methods": {"method"},
    "health-checks": {"health"},
    "traffic": {"traffic"},
    "dns": {"dns"},
    "android-system": {"app", "system", "exit", "memory", "gap"},
}
MEMBERS = {"summary.txt", "summary.json", "manifest.json", "timeline.jsonl", "errors.jsonl",
           "simulator-feedback.json"} | {section + ".json" for section in SECTIONS}
PRIVATE = re.compile(
    r"(?<![0-9])(?:[0-9]{1,3}\.){3}[0-9]{1,3}(?![0-9])|(?:\b[0-9a-f]{2}:){5}[0-9a-f]{2}\b"
    r"|[\w%+-]+@[\w.-]+\.[a-z]{2,}|BEGIN (?:CERTIFICATE|.*PRIVATE KEY)"
    r'|"(?:secret|token|key|password|imei|imsi|ssid|bssid|hostname|qname|endpoint|address|latitude|longitude)"\s*:',
    re.IGNORECASE,
)


def require(ok, message):
    if not ok:
        raise ValueError(message)


def verify(path, profile=None, stall=False):
    secrets = []
    if profile:
        require(profile.stat().st_size <= 65536, "Use a bounded lab profile.")
        fixture = json.loads(profile.read_bytes())
        secrets.extend(fixture.get(k) for k in ("gateway", "dns", "certificate", "wireguard"))
        secrets.extend(m.get("secret") for m in fixture.get("methods", ()))
    require(path.stat().st_size <= 4_000_000, "ZIP is too large.")
    data = {}
    with zipfile.ZipFile(path) as archive:
        items = archive.infolist()
        require(len(items) == len(MEMBERS) and {i.orig_filename for i in items} == MEMBERS,
                "Unexpected archive entries.")
        for item in items:
            require(item.file_size <= 2_500_000 and item.compress_type in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED),
                    "Unexpected entry size or compression.")
            text = archive.read(item).decode()
            require(not PRIVATE.search(text) and not any(s and s in text for s in secrets),
                    "Possible sensitive value. Do not share.")
            for token in re.findall(r"[0-9a-fA-F:]{4,}", text):
                if ":" not in token:
                    continue
                try:
                    ipaddress.IPv6Address(token)
                except ValueError:
                    continue
                raise ValueError("Possible IPv6 address. Do not share.")
            if item.filename.endswith(".json"):
                obj = json.loads(text)
                require(obj["schema"] == "colt-live/v1", "Unexpected schema.")
                data[item.filename] = obj
            elif item.filename.endswith(".jsonl"):
                data[item.filename] = [json.loads(line) for line in text.splitlines()]
    events = data["timeline.jsonl"]
    summary, manifest = data["summary.json"], data["manifest.json"]
    review = data["simulator-feedback.json"]
    require(review["events"] == events and len(events) == manifest["events"] <= 8000, "Inconsistent event counts.")
    require(review["report_id"] == summary["report_id"] == manifest["report_id"], "Report IDs differ.")
    require(all(e["v"] == 1 and type(e["utc_ms"]) is int and type(e["mono_ms"]) is int for e in events),
            "Missing clocks or unexpected row version.")
    for section, kinds in SECTIONS.items():
        require(data[section + ".json"]["events"] == [e for e in events if e["kind"] in kinds],
                "A section differs from the timeline.")
    if stall:
        codes = {f["code"] for f in summary["findings"]}
        require({"stall", "dns_gateway"} <= codes and summary["internet"] == "possible_stall",
                "Expected a stall with successful gateway checks and DNS failures.")
        require(summary["service_last"] == "running" and summary["gateway"] == "recent_active_reply",
                "Missing service or gateway evidence.")
    print(f"Verified {len(MEMBERS)} files and {len(events)} timeline entries.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("--profile", type=Path)
    parser.add_argument("--stall", action="store_true")
    args = parser.parse_args()
    try:
        verify(args.archive, args.profile, args.stall)
    except (OSError, EOFError, ValueError, TypeError, KeyError, AttributeError, RuntimeError, zipfile.BadZipFile):
        sys.exit("Diagnostic verification failed. Keep the report private.")


if __name__ == "__main__":
    main()
