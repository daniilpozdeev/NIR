"""Build deterministic speech recordings from local RUSLAN CC BY-NC-SA samples."""

import audioop
import csv
import hashlib
import wave
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
AUDIO = ROOT / "audio"
OUTPUT = AUDIO / "dataset"
EXPERIMENTS = ROOT / "experiments"
RATE = 16000


def load(number: int) -> bytes:
    path = AUDIO / f"ruslan-{number:02d}.wav"
    if not path.is_file():
        raise FileNotFoundError(f"Missing {path}; see audio/README.md")
    with wave.open(str(path), "rb") as source:
        if source.getnchannels() != 1 or source.getsampwidth() != 2 or source.getcomptype() != "NONE":
            raise ValueError(f"Expected mono 16-bit PCM WAV: {path}")
        frames = source.readframes(source.getnframes())
        if source.getframerate() != RATE:
            frames, _ = audioop.ratecv(frames, 2, 1, source.getframerate(), RATE, None)
        return frames


def write(name: str, parts: list[bytes]) -> tuple[str, str, float, str]:
    path = OUTPUT / name
    pcm = b"".join(parts)
    with wave.open(str(path), "wb") as target:
        target.setnchannels(1)
        target.setsampwidth(2)
        target.setframerate(RATE)
        target.writeframes(pcm)
    return name.removesuffix(".wav"), f"../audio/dataset/{name}", len(pcm) / (RATE * 2), hashlib.sha256(path.read_bytes()).hexdigest()


def manifest(name: str, records: list[tuple[str, str, float, str]]) -> None:
    with (EXPERIMENTS / name).open("w", encoding="utf-8", newline="") as handle:
        writer = csv.writer(handle)
        writer.writerow(("recording_id", "file_path", "duration_s"))
        for recording_id, path, duration, _ in records:
            writer.writerow((recording_id, path, f"{duration:.6f}"))


def main() -> None:
    OUTPUT.mkdir(parents=True, exist_ok=True)
    EXPERIMENTS.mkdir(parents=True, exist_ok=True)
    samples = {number: load(number) for number in range(1, 10)}
    with (EXPERIMENTS / "source_checksums.csv").open("w", encoding="utf-8", newline="") as handle:
        writer = csv.writer(handle)
        writer.writerow(("filename", "sha256"))
        for number in samples:
            path = AUDIO / f"ruslan-{number:02d}.wav"
            writer.writerow((path.name, hashlib.sha256(path.read_bytes()).hexdigest()))
    short = []
    for index in range(8):
        order = [((index + offset) % 9) + 1 for offset in range(9)]
        chosen = []
        seconds = 0.0
        for number in order:
            length = len(samples[number]) / (RATE * 2)
            if seconds + length > 13.0:
                continue
            chosen.append(samples[number])
            seconds += length
            if seconds >= 11.0:
                break
        short.append(write(f"short-{index + 1:02d}.wav", chosen))
    cycle = [samples[number] for number in range(1, 10)]
    medium = write("medium.wav", cycle + cycle[:3])
    long = write("long.wav", cycle * 3)
    manifest("homogeneous.csv", short)
    manifest("heterogeneous.csv", [long, *short[:6], medium])
    with (EXPERIMENTS / "dataset_checksums.csv").open("w", encoding="utf-8", newline="") as handle:
        writer = csv.writer(handle)
        writer.writerow(("recording_id", "duration_s", "sha256"))
        for recording_id, _, duration, checksum in [*short, medium, long]:
            writer.writerow((recording_id, f"{duration:.6f}", checksum))
    print(f"Created {len(short) + 2} recordings; homogeneous=8, heterogeneous=8")


if __name__ == "__main__":
    main()
