"""Compatibility entry point for the standalone package builder."""

from pathlib import Path
from runpy import run_path

if __name__ == "__main__":
    run_path(str(Path(__file__).resolve().parents[1] / "scripts" / "package.py"), run_name="__main__")
