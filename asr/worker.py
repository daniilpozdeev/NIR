"""Долгоживущий ASR Worker: один JSON-объект на строку stdin/stdout."""

import argparse
import json
import sys
from pathlib import Path

from faster_whisper import WhisperModel


def emit(message: dict) -> None:
    print(json.dumps(message, ensure_ascii=False), flush=True)


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--model", default="tiny")
    parser.add_argument("--cpu-threads", type=int, default=1)
    parser.add_argument("--compute-type", choices=("int8", "float32"), default="int8")
    parser.add_argument("--language", default="ru")
    parser.add_argument("--beam-size", type=int, default=1)
    parser.add_argument("--model-cache", type=Path, default=Path(".models"))
    parser.add_argument("--offline", action="store_true")
    args = parser.parse_args()
    if args.cpu_threads < 1 or args.beam_size < 1:
        parser.error("--cpu-threads and --beam-size must be positive")
    return args


def main() -> int:
    args = parse_args()
    try:
        model = WhisperModel(
            args.model,
            device="cpu",
            compute_type=args.compute_type,
            cpu_threads=args.cpu_threads,
            download_root=str(args.model_cache.resolve()),
            local_files_only=args.offline,
        )
    except Exception as exc:
        print(f"Ошибка загрузки ASR-модели: {exc}", file=sys.stderr, flush=True)
        return 1

    emit({"type": "ready"})
    for line in sys.stdin:
        try:
            request = json.loads(line)
        except json.JSONDecodeError as exc:
            emit({"type": "result", "job_id": "", "error": f"invalid JSON: {exc}"})
            continue
        if not isinstance(request, dict):
            emit({"type": "result", "job_id": "", "error": "invalid request"})
            continue
        if request.get("type") == "shutdown":
            return 0
        job_id = request.get("job_id")
        if request.get("type") != "transcribe" or not isinstance(job_id, str) or not job_id:
            emit({"type": "result", "job_id": job_id if isinstance(job_id, str) else "", "error": "invalid request"})
            continue
        try:
            audio = Path(request["audio_path"]).resolve()
            if not audio.is_file() or audio.stat().st_size == 0:
                raise ValueError(f"audio file missing or empty: {audio}")
            segments, info = model.transcribe(
                str(audio),
                language=None if args.language == "auto" else args.language,
                beam_size=args.beam_size,
            )
            text = " ".join(segment.text.strip() for segment in segments if segment.text.strip())
            emit({"type": "result", "job_id": job_id, "text": text, "language": info.language})
        except Exception as exc:
            print(f"Ошибка задания {job_id}: {exc}", file=sys.stderr, flush=True)
            emit({"type": "result", "job_id": job_id, "error": str(exc)})
    return 0


if __name__ == "__main__":
    sys.stdin.reconfigure(encoding="utf-8")
    sys.stdout.reconfigure(encoding="utf-8")
    sys.stderr.reconfigure(encoding="utf-8")
    raise SystemExit(main())
