"""Build the coverage index from the two locally checked-out source snapshots."""

import argparse
import json
import re
import subprocess
from pathlib import Path
from urllib.parse import unquote

LIBRARY = "https://github.com/irandigitalresistance/censorship-bypass-library/blob"
SIMULATOR = "https://github.com/irandigitalresistance/iran-censorship-simulator/blob"
LIBRARY_ENTRY = re.compile(r"^\*\*\[([^\]]+)\]\(\./([^()]+/README\.md)\)\*\*")
INSPECTION_REFERENCES = {55, 58, 61, 62}


def revision(root):
    return subprocess.check_output(["git", "-C", root, "rev-parse", "HEAD"], text=True).strip()


def snapshot(root, commit, file):
    return subprocess.check_output(["git", "-C", root, "show", f"{commit}:{file}"], text=True)


def library_index(root, commit):
    rows = []
    section = "Library"
    for line in snapshot(root, commit, "README.md").splitlines():
        if line.startswith("## "):
            section = line[3:]
        match = LIBRARY_ENTRY.match(line)
        if not match:
            continue
        name, path = match.groups()
        heading = snapshot(root, commit, unquote(path)).splitlines()[0]
        upstream = re.search(r"\((https://[^ )]+)\)", heading)
        row = dict(name=name, family=section, source=f"{LIBRARY}/{commit}/{path}",
                   status="reference-only", note="No execution of this project is recorded by COLT.")
        if upstream:
            row["upstream"] = upstream.group(1)
        if name == "curl and libcurl":
            row.update(status="supporting-check", note="The simulator runner can check the existing curl binary against a COLT fixture.")
        if name == "Unbound":
            row.update(status="local-substitute", note="The simulator DNS fixture supports a local lookup check. Unbound itself is untested.")
        rows.append(row)
    if not rows:
        raise ValueError("No library entries found")
    return rows


def simulator_index(root, commit):
    files = subprocess.check_output([
        "git", "-C", root, "ls-tree", "-r", "--name-only", commit, "--",
        "evidence/access-methods/methods",
    ], text=True).splitlines()
    rows = []
    for path in files:
        if not path.endswith("/method.json"):
            continue
        method = json.loads(snapshot(root, commit, path))
        number = int(method["id"])
        status = "reference-only"
        note = "No implementation of this method is exercised by COLT."
        if number in INSPECTION_REFERENCES:
            status = "excluded"
            note = "Inspection evasion and exploit behavior are outside COLT's executable tests."
        if number in (9, 11):
            status = "lab-fixture"
            note = "The standard HTTPS file fixture uses a fixed lab address and a trusted local certificate."
        rows.append(dict(id=number, name=method["name"], family=method["family"],
                         source=f"{SIMULATOR}/{commit}/{path}", status=status, note=note))
    return sorted(rows, key=lambda row: row["id"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--library", default="../censorship-bypass-library")
    parser.add_argument("--simulator", default="../filtering")
    parser.add_argument("--output", type=Path, default=Path("methods/catalog.json"))
    args = parser.parse_args()
    library_commit, simulator_commit = revision(args.library), revision(args.simulator)
    result = {
        "library_revision": library_commit,
        "simulator_revision": simulator_commit,
        "library": library_index(args.library, library_commit),
        "simulator": simulator_index(args.simulator, simulator_commit),
    }
    args.output.write_text(json.dumps(result, indent=2, ensure_ascii=False) + "\n")
    print(f'{len(result["library"])} library entries, {len(result["simulator"])} simulator methods')


if __name__ == "__main__":
    main()
