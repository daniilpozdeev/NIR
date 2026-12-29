"""Распознавание одного локального аудиофайла для этапа 1 НИР."""

import argparse
import json
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from uuid import uuid4


def positive_int(value: str) -> int:
    number = int(value)
    if number < 1:
        raise argparse.ArgumentTypeError("значение должно быть положительным")
    return number


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("audio", type=Path, help="путь к локальному аудиофайлу")
    parser.add_argument("--model", default="tiny", help="имя или путь к локальной модели (по умолчанию: tiny)")
    parser.add_argument("--language", default="ru", help="код языка или auto (по умолчанию: ru)")
    parser.add_argument("--cpu-threads", type=positive_int, default=1, help="число потоков CPU (по умолчанию: 1)")
    parser.add_argument("--compute-type", choices=("int8", "float32"), default="int8")
    parser.add_argument("--beam-size", type=positive_int, default=1)
    parser.add_argument("--model-cache", type=Path, default=Path(".models"))
    parser.add_argument("--offline", action="store_true", help="использовать только уже скачанную модель")
    parser.add_argument("--output", type=Path, default=Path("results/asr-single"), help="каталог для папок запусков")
    return parser.parse_args()


def transcribe_one(args: argparse.Namespace) -> tuple[dict, Path]:
    audio = args.audio.resolve()
    if not audio.is_file():
        raise ValueError(f"аудиофайл не найден: {audio}")
    if audio.stat().st_size == 0:
        raise ValueError(f"аудиофайл пуст: {audio}")

    try:
        from faster_whisper import WhisperModel
    except ImportError as exc:
        raise RuntimeError("установите зависимости: python -m pip install -r asr/requirements.txt") from exc

    model_cache = args.model_cache.resolve()
    model_cache.mkdir(parents=True, exist_ok=True)
    overall_start = time.perf_counter()
    model_start = time.perf_counter()
    model = WhisperModel(
        args.model,
        device="cpu",
        compute_type=args.compute_type,
        cpu_threads=args.cpu_threads,
        download_root=str(model_cache),
        local_files_only=args.offline,
    )
    model_load_s = time.perf_counter() - model_start

    processing_start = time.perf_counter()
    segments, info = model.transcribe(
        str(audio),
        language=None if args.language == "auto" else args.language,
        beam_size=args.beam_size,
    )
    # faster-whisper возвращает генератор: чтение сегментов входит в измерение.
    recognized_segments = [
        {"start_s": segment.start, "end_s": segment.end, "text": segment.text.strip()}
        for segment in segments
    ]
    processing_s = time.perf_counter() - processing_start
    total_s = time.perf_counter() - overall_start
    text = " ".join(segment["text"] for segment in recognized_segments if segment["text"])

    run_id = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ") + "-" + uuid4().hex[:8]
    output_dir = args.output.resolve() / run_id
    output_dir.mkdir(parents=True, exist_ok=False)
    result = {
        "run_id": run_id,
        "audio": str(audio),
        "model": args.model,
        "device": "cpu",
        "compute_type": args.compute_type,
        "cpu_threads": args.cpu_threads,
        "beam_size": args.beam_size,
        "requested_language": args.language,
        "detected_language": info.language,
        "model_load_s": model_load_s,
        "processing_s": processing_s,
        "total_s": total_s,
        "text": text,
        "segments": recognized_segments,
    }
    (output_dir / "transcript.txt").write_text(text + "\n", encoding="utf-8")
    (output_dir / "transcript.json").write_text(
        json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    return result, output_dir


def main() -> int:
    args = parse_args()
    try:
        result, output_dir = transcribe_one(args)
    except Exception as exc:
        print(f"Ошибка распознавания: {exc}", file=sys.stderr)
        return 1
    print(result["text"] or "(речь не обнаружена)")
    print(f"Распознавание: {result['processing_s']:.3f} с; загрузка модели: {result['model_load_s']:.3f} с")
    print(f"Результаты: {output_dir}")
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    sys.stderr.reconfigure(encoding="utf-8")
    raise SystemExit(main())
