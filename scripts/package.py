"""Package the two Linux executables and their documentation."""

import argparse
import gzip
import hashlib
import io
import tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def package(arch, version, destination):
    compiled = ROOT / "build" / "linux" / arch
    files = [
        ("colt-client", compiled / "colt-client", 0o755),
        ("colt-server", compiled / "colt-server", 0o755),
        ("README.md", ROOT / "README.md", 0o644),
        ("README.fa.md", ROOT / "README.fa.md", 0o644),
        ("docs/reliability.md", ROOT / "docs" / "reliability.md", 0o644),
        ("docs/bale.md", ROOT / "docs" / "bale.md", 0o644),
        ("docs/methods.md", ROOT / "docs" / "methods.md", 0o644),
        ("docs/library.md", ROOT / "docs" / "library.md", 0o644),
        ("docs/experiments.md", ROOT / "docs" / "experiments.md", 0o644),
        ("docs/stability.md", ROOT / "docs" / "stability.md", 0o644),
        ("docs/verification.md", ROOT / "docs" / "verification.md", 0o644),
    ]
    name = destination / f"colt-{version}-linux-{arch}.tar.gz"
    with name.open("wb") as stream, gzip.GzipFile(fileobj=stream, mode="wb", mtime=0, filename="") as gz:
        with tarfile.open(fileobj=gz, mode="w") as archive:
            for label, source, mode in files:
                data = source.read_bytes()
                entry = tarfile.TarInfo(name=label)
                entry.size, entry.mode = len(data), mode
                archive.addfile(entry, io.BytesIO(data))
    with tarfile.open(name) as archive:
        if archive.getnames() != [entry[0] for entry in files]:
            raise RuntimeError("The package contents differ from the build")
        for label, source, _ in files:
            if archive.extractfile(label).read() != source.read_bytes():
                raise RuntimeError("A packaged file differs from its source")
    digest = hashlib.sha256()
    with name.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return f"{digest.hexdigest()}  {name.name}\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", default="0.0.29")
    args = parser.parse_args()
    if not all(part.isdigit() for part in args.version.split(".")) or args.version.count(".") != 2:
        parser.error("Use a numeric version like 0.1.0")
    destination = ROOT / "build" / "packages"
    destination.mkdir(parents=True, exist_ok=True)
    records = [package(arch, args.version, destination) for arch in ("amd64", "arm64")]
    (destination / "SHA256SUMS").write_text("".join(records))
    print("".join(records), end="")


if __name__ == "__main__":
    main()
