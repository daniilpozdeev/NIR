"""Summarize saved experiment runs and draw four traceable Russian-labelled figures."""

import argparse
import csv
import json
import statistics
from collections import defaultdict
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt

ROOT = Path(__file__).resolve().parents[1]
ALGORITHMS = ("rr", "least-queue", "least-workload")
LABELS = {"rr": "Циклический", "least-queue": "Мин. очередь", "least-workload": "Мин. длительность"}
COLORS = {"rr": "#3565A3", "least-queue": "#D18A2B", "least-workload": "#27856A"}
METRICS = ("makespan_s", "mean_turnaround_s", "mean_waiting_s", "assigned_imbalance_s", "busy_imbalance_s")


def read_runs(input_root: Path, repeats: int, workers: int):
    runs = []
    loads = []
    expected = {
        (mode, "A", repeat, "rr", count)
        for mode in ("mock", "asr")
        for repeat in range(1, repeats + 1)
        for count in range(1, workers + 1)
    }
    expected.update(
        (mode, scenario, repeat, algorithm, workers)
        for mode in ("mock", "asr")
        for scenario in ("B", "C")
        for repeat in range(1, repeats + 1)
        for algorithm in ALGORITHMS
    )
    seen = set()
    reference_inputs = {}
    reference_settings = {}
    for mode in ("mock", "asr"):
        for folder in sorted((input_root / mode).iterdir()):
            if not folder.is_dir():
                continue
            meta_path = folder / "meta.json"
            metrics_path = folder / "metrics.csv"
            meta = json.loads(meta_path.read_text(encoding="utf-8"))
            with metrics_path.open(encoding="utf-8", newline="") as handle:
                jobs = list(csv.DictReader(handle))
            key = (mode, meta["scenario"], meta["repeat"], meta["algorithm"], meta["workers"])
            if key in seen or key not in expected or meta["mode"] != mode or meta["run_id"] != folder.name:
                raise ValueError(f"Unexpected or duplicate run: {folder}")
            seen.add(key)
            if meta["failed_jobs"] or meta["completed_jobs"] != len(jobs) or len(jobs) != 8:
                raise ValueError(f"Failed/incomplete run, stop analysis: {folder}")
            if any(job["status"] != "COMPLETED" for job in jobs):
                raise ValueError(f"Non-completed job, stop analysis: {folder}")
            input_signature = tuple((job["filename"], job["duration_s"]) for job in jobs)
            previous = reference_inputs.setdefault(meta["scenario"], input_signature)
            if input_signature != previous:
                raise ValueError(f"Input order/durations differ in {folder}")
            settings = (
                (meta.get("model"), meta.get("cpu_threads"), meta.get("compute_type"), meta.get("beam_size"), meta.get("language"))
                if mode == "asr" else (meta.get("mock_scale"),)
            )
            previous_settings = reference_settings.setdefault(mode, settings)
            if settings != previous_settings:
                raise ValueError(f"{mode} settings differ in {folder}")
            assigned = [float(load["assigned_audio_s"]) for load in meta["worker_loads"]]
            busy = [float(load["busy_s"]) for load in meta["worker_loads"]]
            if len(assigned) != meta["workers"]:
                raise ValueError(f"Worker load count differs in {folder}")
            if abs(sum(assigned) - sum(float(job["duration_s"]) for job in jobs)) > 0.01:
                raise ValueError(f"Assigned audio differs from jobs in {folder}")
            if abs(sum(busy) - sum(float(job["processing_s"]) for job in jobs)) > 0.01:
                raise ValueError(f"Worker time differs from jobs in {folder}")
            run = {
                "run_id": meta["run_id"], "mode": mode, "scenario": meta["scenario"],
                "repeat": meta["repeat"], "algorithm": meta["algorithm"], "workers": meta["workers"],
                "jobs": len(jobs), "makespan_s": float(meta["makespan_s"]),
                "mean_turnaround_s": statistics.mean(float(job["turnaround_s"]) for job in jobs),
                "mean_waiting_s": statistics.mean(float(job["waiting_s"]) for job in jobs),
                "assigned_imbalance_s": max(assigned) - min(assigned),
                "busy_imbalance_s": max(busy) - min(busy),
                "source_meta": meta_path.relative_to(ROOT).as_posix(),
                "source_metrics": metrics_path.relative_to(ROOT).as_posix(),
            }
            runs.append(run)
            for load in meta["worker_loads"]:
                loads.append({
                    "run_id": meta["run_id"], "mode": mode, "scenario": meta["scenario"],
                    "repeat": meta["repeat"], "algorithm": meta["algorithm"], "workers": meta["workers"],
                    "worker_id": load["id"], "jobs": load["jobs"],
                    "assigned_audio_s": float(load["assigned_audio_s"]), "busy_s": float(load["busy_s"]),
                    "source_meta": meta_path.relative_to(ROOT).as_posix(),
                })
    if seen != expected:
        raise ValueError(f"Incomplete matrix: missing {sorted(expected - seen)}")
    if reference_inputs["A"] != reference_inputs["B"]:
        raise ValueError("Scenarios A and B use different input files")
    return runs, loads


def summary_rows(runs):
    groups = defaultdict(list)
    for run in runs:
        groups[(run["mode"], run["scenario"], run["algorithm"], run["workers"])].append(run)
    result = []
    for (mode, scenario, algorithm, workers), group in sorted(groups.items()):
        group.sort(key=lambda run: run["repeat"])
        for metric in METRICS:
            values = [run[metric] for run in group]
            result.append({
                "mode": mode, "scenario": scenario, "algorithm": algorithm, "workers": workers,
                "metric": metric, "n": len(values), "mean": statistics.mean(values),
                "median": statistics.median(values), "min": min(values), "max": max(values),
                "range": max(values) - min(values),
                "stdev": statistics.stdev(values) if len(values) > 1 else 0.0,
                "run_ids": ";".join(run["run_id"] for run in group),
            })
    return result


def write_csv(path: Path, fieldnames: list[str], rows: list[dict]):
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("w", encoding="utf-8-sig", newline="") as handle:
        writer = csv.DictWriter(handle, fieldnames=fieldnames)
        writer.writeheader()
        writer.writerows(rows)


def draw_metric(summary, runs, mode: str, metric: str, title: str, filename: Path, repeats: int, workers: int):
    lookup = {(row["mode"], row["scenario"], row["algorithm"], int(row["workers"]), row["metric"]): row for row in summary}
    fig, axes = plt.subplots(1, 3, figsize=(16, 5), layout="constrained")
    for ax, scenario in zip(axes, ("A", "B", "C")):
        configs = [("rr", count) for count in range(1, workers + 1)] if scenario == "A" else [(algorithm, workers) for algorithm in ALGORITHMS]
        labels = [str(count) for _, count in configs] if scenario == "A" else [LABELS[algorithm] for algorithm, _ in configs]
        for index, (algorithm, count) in enumerate(configs):
            row = lookup[(mode, scenario, algorithm, count, metric)]
            mean, low, high = (float(row[name]) for name in ("mean", "min", "max"))
            ax.bar(index, mean, width=0.66, color=COLORS[algorithm])
            ax.errorbar(index, mean, yerr=[[mean - low], [high - mean]], fmt="none", color="#20242A", capsize=5, linewidth=1.3)
            points = [run[metric] for run in runs if (run["mode"], run["scenario"], run["algorithm"], run["workers"]) == (mode, scenario, algorithm, count)]
            offsets = [0.0] if len(points) == 1 else [-0.12 + 0.24 * n / (len(points) - 1) for n in range(len(points))]
            for offset, value in zip(offsets, points):
                ax.scatter(index + offset, value, s=22, facecolor="white", edgecolor="#20242A", linewidth=0.8, zorder=4)
        ax.set_xticks(range(len(configs)), labels, rotation=14 if scenario != "A" else 0, ha="right" if scenario != "A" else "center")
        ax.set_ylabel("Время, с")
        ax.set_title({"A": "A · число обработчиков", "B": "B · однородная партия", "C": "C · неоднородная партия"}[scenario])
        ax.grid(axis="y", alpha=0.25)
        ax.set_axisbelow(True)
        ax.set_ylim(bottom=0)
    fig.suptitle(f"{title} · {mode.upper()} · повторов: {repeats}", fontsize=14)
    fig.supxlabel("Столбец — среднее; усики — минимум и максимум; точки — отдельные запуски", fontsize=9)
    filename.parent.mkdir(parents=True, exist_ok=True)
    fig.savefig(filename, dpi=180, bbox_inches="tight")
    plt.close(fig)


def draw_worker_load(loads, mode: str, filename: Path, repeats: int, workers: int):
    fig, axes = plt.subplots(1, 2, figsize=(13, 5), layout="constrained")
    for ax, (field, title) in zip(axes, (("assigned_audio_s", "Назначенная длительность аудио"), ("busy_s", "Фактическое рабочее время"))):
        for algorithm_index, algorithm in enumerate(ALGORITHMS):
            positions = [worker + (algorithm_index - 1) * 0.25 for worker in range(1, workers + 1)]
            values = [statistics.mean(float(load[field]) for load in loads if (load["mode"], load["scenario"], load["algorithm"], load["worker_id"]) == (mode, "C", algorithm, worker)) for worker in range(1, workers + 1)]
            ax.bar(positions, values, width=0.23, color=COLORS[algorithm], label=LABELS[algorithm])
        ax.set_xticks(range(1, workers + 1), [f"Обработчик {worker}" for worker in range(1, workers + 1)])
        ax.set_ylabel("Время, с")
        ax.set_title(title)
        ax.grid(axis="y", alpha=0.25)
        ax.set_axisbelow(True)
        ax.set_ylim(bottom=0)
    axes[0].legend(loc="upper right", fontsize=9)
    fig.suptitle(f"Нагрузка по обработчикам · сценарий C · {mode.upper()} · среднее {repeats} повторов", fontsize=14)
    filename.parent.mkdir(parents=True, exist_ok=True)
    fig.savefig(filename, dpi=180, bbox_inches="tight")
    plt.close(fig)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--input", type=Path, default=ROOT / "results" / "experiments")
    parser.add_argument("--output", type=Path, default=ROOT / "results" / "analysis")
    parser.add_argument("--graphs", type=Path, default=ROOT / "graphs")
    parser.add_argument("--plot-mode", choices=("asr", "mock"), default="asr")
    parser.add_argument("--repeats", type=int, default=3)
    parser.add_argument("--workers", type=int, default=3)
    args = parser.parse_args()
    runs, loads = read_runs(args.input.resolve(), args.repeats, args.workers)
    summary = summary_rows(runs)
    write_csv(args.output / "run_metrics.csv", list(runs[0]), runs)
    write_csv(args.output / "worker_load.csv", list(loads[0]), loads)
    write_csv(args.output / "summary.csv", list(summary[0]), summary)
    graph_dir = args.graphs / args.plot_mode
    draw_metric(summary, runs, args.plot_mode, "makespan_s", "Время обработки всей партии", graph_dir / "01_makespan.png", args.repeats, args.workers)
    draw_metric(summary, runs, args.plot_mode, "mean_turnaround_s", "Среднее полное время задания", graph_dir / "02_turnaround.png", args.repeats, args.workers)
    draw_metric(summary, runs, args.plot_mode, "mean_waiting_s", "Среднее ожидание задания", graph_dir / "03_waiting.png", args.repeats, args.workers)
    draw_worker_load(loads, args.plot_mode, graph_dir / "04_worker_load.png", args.repeats, args.workers)
    print(f"Analyzed {len(runs)} runs; CSV: {args.output}; 4 {args.plot_mode} graphs: {graph_dir}")


if __name__ == "__main__":
    main()
