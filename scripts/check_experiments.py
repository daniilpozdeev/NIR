"""Check that a stage-5 matrix is complete and every input is represented once."""

import argparse
import csv
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
ALGORITHMS = ("rr", "least-queue", "least-workload")


def manifest_names(scenario: str) -> list[str]:
    filename = "heterogeneous.csv" if scenario == "C" else "homogeneous.csv"
    with (ROOT / "experiments" / filename).open(encoding="utf-8", newline="") as handle:
        return [Path(row["file_path"]).name for row in csv.DictReader(handle)]


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=("mock", "asr"), required=True)
    parser.add_argument("--repeats", type=int, default=3)
    parser.add_argument("--workers", type=int, default=3)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    root = args.output or ROOT / "results" / "experiments" / args.mode
    expected = {
        ("A", repeat, "rr", worker)
        for repeat in range(1, args.repeats + 1)
        for worker in range(1, args.workers + 1)
    }
    expected.update(
        (scenario, repeat, algorithm, args.workers)
        for scenario in ("B", "C")
        for repeat in range(1, args.repeats + 1)
        for algorithm in ALGORITHMS
    )
    actual = set()
    jobs = 0
    for folder in sorted(root.iterdir()):
        if not folder.is_dir():
            continue
        meta = json.loads((folder / "meta.json").read_text(encoding="utf-8"))
        key = (meta["scenario"], meta["repeat"], meta["algorithm"], meta["workers"])
        if key in actual:
            raise ValueError(f"duplicate configuration: {key}")
        actual.add(key)
        if meta["mode"] != args.mode or meta["run_id"] != folder.name:
            raise ValueError(f"metadata mismatch: {folder}")
        with (folder / "metrics.csv").open(encoding="utf-8", newline="") as handle:
            rows = list(csv.DictReader(handle))
        json_rows = json.loads((folder / "metrics.json").read_text(encoding="utf-8"))
        errors = json.loads((folder / "errors.json").read_text(encoding="utf-8"))
        names = manifest_names(meta["scenario"])
        if [row["filename"] for row in rows] != names:
            raise ValueError(f"input order/count mismatch: {folder}")
        if [row["job_id"] for row in rows] != [f"job-{index:06d}" for index in range(1, len(names) + 1)]:
            raise ValueError(f"missing or duplicated job ID: {folder}")
        if len(rows) != meta["total_jobs"] or len(rows) != meta["completed_jobs"] + meta["failed_jobs"]:
            raise ValueError(f"job counts mismatch: {folder}")
        if len(json_rows) != len(rows) or len(errors) != meta["failed_jobs"] or meta["makespan_s"] <= 0:
            raise ValueError(f"JSON/CSV or makespan mismatch: {folder}")
        for row in rows:
            if row["run_id"] != meta["run_id"] or row["algorithm"] != meta["algorithm"] or int(row["worker_id"]) not in range(1, meta["workers"] + 1):
                raise ValueError(f"assignment metadata mismatch: {folder}/{row['job_id']}")
            if not all(row[field] for field in ("assigned_at", "started_at", "finished_at")):
                raise ValueError(f"missing timestamps: {folder}/{row['job_id']}")
            waiting, processing, turnaround = (float(row[field]) for field in ("waiting_s", "processing_s", "turnaround_s"))
            if min(waiting, processing) < 0 or turnaround < waiting + processing - 0.00001:
                raise ValueError(f"invalid timing: {folder}/{row['job_id']}")
            if row["status"] == "COMPLETED":
                if row["error"] or not (folder / row["job_id"] / "transcript.txt").is_file():
                    raise ValueError(f"invalid completed job: {folder}/{row['job_id']}")
            elif row["status"] != "FAILED" or not row["error"]:
                raise ValueError(f"invalid job status: {folder}/{row['job_id']}")
        jobs += len(rows)
    if actual != expected:
        raise ValueError(f"matrix mismatch; missing={sorted(expected - actual)}, extra={sorted(actual - expected)}")
    print(f"{args.mode}: {len(actual)} runs, {jobs} jobs, matrix and per-run files verified")


if __name__ == "__main__":
    main()
