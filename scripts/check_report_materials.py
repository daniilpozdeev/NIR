"""Check local report links, Mermaid sources, figures and copied ASR table values."""

import csv
import math
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def main() -> None:
    files = [ROOT / "README.md", *(ROOT / "docs").glob("*.md"), ROOT / "report" / "README.md", ROOT / "graphs" / "README.md"]
    missing = []
    for file in files:
        for target in re.findall(r"\[[^]]+\]\(([^)]+)\)", file.read_text(encoding="utf-8")):
            if target.startswith(("https://", "http://", "#")):
                continue
            if not (file.parent / target.split("#", 1)[0]).exists():
                missing.append((file.relative_to(ROOT), target))
    if missing:
        raise ValueError(f"Broken local Markdown links: {missing}")
    diagrams = (ROOT / "docs" / "diagrams.md").read_text(encoding="utf-8")
    if diagrams.count("```mermaid") != 6 or diagrams.count("```") != 12:
        raise ValueError("Expected six complete Mermaid diagrams")
    if len(list((ROOT / "graphs" / "asr").glob("*.png"))) != 4:
        raise ValueError("Expected four real-ASR figures")

    with (ROOT / "results" / "analysis" / "summary.csv").open(encoding="utf-8-sig", newline="") as handle:
        summary = list(csv.DictReader(handle))
    lookup = {(row["scenario"], row["algorithm"], int(row["workers"]), row["metric"]): row for row in summary if row["mode"] == "asr"}
    report = (ROOT / "docs" / "draft_report.md").read_text(encoding="utf-8")
    start = re.search(r"^## 4\..*$", report, re.MULTILINE)
    end = re.search(r"^## 5\..*$", report, re.MULTILINE)
    if start is None or end is None:
        raise ValueError("Report result section is missing")
    rows_checked = 0
    for line in report[start.end():end.start()].splitlines():
        if not re.match(r"^\| [ABC] \|", line):
            continue
        cells = [cell.strip() for cell in line.strip("|").split("|")]
        scenario, label, count = cells[:3]
        algorithm = {"RR": "rr", "Least Queue": "least-queue", "Least Workload": "least-workload"}[label]
        for metric, printed in (("makespan_s", cells[3]), ("mean_waiting_s", cells[5]), ("mean_turnaround_s", cells[6])):
            actual = float(lookup[(scenario, algorithm, int(count), metric)]["mean"])
            if not math.isclose(actual, float(printed.replace(",", ".")), abs_tol=0.0005):
                raise ValueError(f"Report value differs from summary.csv: {scenario}, {algorithm}, {metric}")
        low, high = (float(value.replace(",", ".")) for value in cells[4].split("–"))
        makespan = lookup[(scenario, algorithm, int(count), "makespan_s")]
        if not math.isclose(low, float(makespan["min"]), abs_tol=0.0005) or not math.isclose(high, float(makespan["max"]), abs_tol=0.0005):
            raise ValueError(f"Report range differs from summary.csv: {scenario}, {algorithm}")
        rows_checked += 1
    if rows_checked != 9:
        raise ValueError(f"Expected 9 ASR configurations in report, got {rows_checked}")
    print(f"{len(files)} Markdown files: links exist; 6 Mermaid diagrams; 4 figures; {rows_checked} report rows match summary.csv")


if __name__ == "__main__":
    main()
