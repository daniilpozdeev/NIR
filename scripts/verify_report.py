"""Run report checks and save their actual console output as a private text log."""

import platform
import shutil
import subprocess
import sys
from datetime import datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
LOG = ROOT / "report" / "verification_log.txt"


def main() -> int:
    go = shutil.which("go")
    if not go and sys.platform == "win32":
        candidate = Path(r"C:\Program Files\Go\bin\go.exe")
        if candidate.is_file():
            go = str(candidate)
    if not go:
        raise FileNotFoundError("Go executable not found")
    python = sys.executable
    commands = [
        [go, "version"],
        [python, "--version"],
        [go, "test", "./..."],
        [go, "vet", "./..."],
        [python, "-m", "py_compile", "scripts/make_dataset.py", "scripts/check_experiments.py", "scripts/plot_results.py", "scripts/check_report_materials.py", "scripts/verify_report.py", "asr/worker.py", "asr/test_worker.py"],
        [python, "-m", "unittest", "discover", "-s", "asr", "-p", "test_*.py", "-v"],
        [python, "scripts/check_experiments.py", "--mode", "mock", "--repeats", "3", "--workers", "3"],
        [python, "scripts/check_experiments.py", "--mode", "asr", "--repeats", "3", "--workers", "3"],
        [python, "scripts/plot_results.py"],
        [python, "scripts/check_report_materials.py"],
    ]
    LOG.parent.mkdir(parents=True, exist_ok=True)
    with LOG.open("w", encoding="utf-8", newline="\n") as handle:
        handle.write("Actual command output; this text file is not a screenshot.\n")
        handle.write(f"Checked at: {datetime.now().astimezone().isoformat()}\n")
        handle.write(f"Platform: {platform.system()} {platform.release()} {platform.version()}\n")
        handle.write("Working directory: project root\n\n")
        for command in commands:
            display = " ".join(Path(part).name if index == 0 else part for index, part in enumerate(command))
            result = subprocess.run(command, cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, encoding="utf-8", errors="replace", check=False)
            handle.write(f"$ {display}\n")
            handle.write(result.stdout)
            if result.stdout and not result.stdout.endswith("\n"):
                handle.write("\n")
            handle.write(f"exit_code={result.returncode}\n\n")
            handle.flush()
            print(f"exit_code={result.returncode}: {display}")
            if result.returncode:
                return result.returncode
        handle.write("ALL CHECKS PASSED\n")
    print(f"Saved {LOG}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
