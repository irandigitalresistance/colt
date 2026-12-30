"""Build the coverage index from the two locally checked-out source snapshots."""

import argparse
import json
import re
import subprocess
from pathlib import Path
from urllib.parse import unquote
from library_review import REVIEW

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
        status, routes, note = REVIEW[name]
        row = dict(name=name, family=section, source=f"{LIBRARY}/{commit}/{path}",
                   status=status, routes=routes, note=note)
        if upstream:
            row["upstream"] = upstream.group(1)
        rows.append(row)
    if len(rows) != len(REVIEW) or set(REVIEW) != {row["name"] for row in rows}:
        raise ValueError("Review every new or renamed library entry exactly once")
    return rows


def render_review(rows):
    routes = {route for row in rows for route in row["routes"]}
    lines = ["# Library coverage", "",
             f'{len(rows)} projects reviewed. {len(routes)} selectable routes. '
             'A route identifies a protocol, carrier or separately tested engine. Several projects may share one route.',
             "", "Each title links to the reviewed guide. **Embedded** identifies linked code. "
             "**Protocol** means COLT implements a shared protocol through another engine. "
             "Both labels describe coverage, without certifying a particular external release. "
             "A dash means there is no standalone route for that entry.",
             "", "See [method checks and fallback](methods.md) for what a successful test proves.",
             "", "| # | Project | Role | Route IDs | Scope |", "| --- | --- | --- | --- | --- |"]
    for i, row in enumerate(rows, 1):
        names = ", ".join(f"`{item}`" for item in row["routes"]) or "—"
        lines.append(f'| {i} | [{row["name"]}]({row["source"]}) | {row["status"]} | {names} | {row["note"]} |')
    return "\n".join(lines) + "\n"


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
    parser.add_argument("--review", type=Path, default=Path("docs/library.md"))
    args = parser.parse_args()
    library_commit, simulator_commit = revision(args.library), revision(args.simulator)
    result = {
        "library_revision": library_commit,
        "simulator_revision": simulator_commit,
        "library": library_index(args.library, library_commit),
        "simulator": simulator_index(args.simulator, simulator_commit),
    }
    args.output.write_text(json.dumps(result, indent=2, ensure_ascii=False) + "\n")
    args.review.write_text(render_review(result["library"]))
    print(f'{len(result["library"])} library entries, {len(result["simulator"])} simulator methods')


if __name__ == "__main__":
    main()
