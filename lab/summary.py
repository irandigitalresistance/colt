"""Combine health, delivery and timing counts across archived trials."""

import json
import statistics
from pathlib import Path

from simulator import write_json

COUNTS = (
    "trials", "verified", "incomplete", "failed", "missing", "integrity_failed",
    "recovery_events", "timing_met", "timing_missed", "timing_inconclusive",
)
FIELDS = ("condition", "direction", "simulated_provider", "simulated_location", "primary", "alternate")


def empty_metrics():
    return dict.fromkeys(COUNTS, 0) | {"observed_pauses_ms": []}


def add(metrics, case):
    for field in COUNTS:
        metrics[field] += case.get(field, 0)
    metrics["observed_pauses_ms"].extend(case.get("observed_pauses_ms", []))


def finish(metrics):
    pauses = metrics.pop("observed_pauses_ms")
    measured = metrics["timing_met"] + metrics["timing_missed"]
    if pauses:
        metrics["median_full_pause_ms"] = statistics.median(pauses)
        metrics["min_full_pause_ms"] = min(pauses)
        metrics["max_full_pause_ms"] = max(pauses)
    metrics["timing_measured"] = measured
    metrics["timing_success_rate"] = metrics["timing_met"] / measured if measured else None
    metrics["verification_rate"] = metrics["verified"] / metrics["trials"] if metrics["trials"] else None
    return metrics


def summarize(work, label):
    plan = json.loads((work / (label + "-suite.json")).read_text())
    totals = empty_metrics()
    groups = {}
    archived = []
    pending = []
    for case, trials in plan["cases"]:
        folder = work / "cases" / (label + "-" + case)
        path = folder / "result.json"
        if not path.is_file():
            pending.append(case)
            continue
        result = json.loads(path.read_text())
        diagnostic = Path(result["diagnostic"]).resolve()
        if not diagnostic.is_relative_to(folder.resolve()):
            raise ValueError("A case diagnostic is outside the experiment directory")
        report = json.loads(diagnostic.read_text())
        archived.append(case)
        add(totals, report["summary"])
        for row in report["groups"]:
            key = tuple(row.get(field, "") for field in FIELDS)
            add(groups.setdefault(key, empty_metrics()), row["metrics"])
    planned = sum(len(trials) for _, trials in plan["cases"])
    finished = finish(totals)
    return {
        "planned_cases": len(plan["cases"]), "archived_cases": len(archived), "pending_cases": pending,
        "planned_trials": planned, "pending_trials": planned - finished["trials"],
        "metrics": finished,
        "groups": [dict(zip(FIELDS, key)) | {"metrics": finish(group)} for key, group in sorted(groups.items())],
    }


def save_summary(work, label):
    report = summarize(work, label)
    write_json(work / "measurements" / (label + "-summary.json"), report)
    return report
