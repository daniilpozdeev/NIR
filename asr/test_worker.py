"""Protocol test for the production Python worker without downloading a model."""

import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

WORKER = Path(__file__).with_name("worker.py")


class WorkerProtocolTest(unittest.TestCase):
    def test_ready_unicode_error_isolation_and_shutdown(self) -> None:
        with tempfile.TemporaryDirectory() as temporary:
            folder = Path(temporary)
            (folder / "faster_whisper.py").write_text(
                "from types import SimpleNamespace\n"
                "class WhisperModel:\n"
                "    def __init__(self, *args, **kwargs): pass\n"
                "    def transcribe(self, path, **kwargs):\n"
                "        return [SimpleNamespace(text=' Привет '), SimpleNamespace(text=' мир ')], SimpleNamespace(language='ru')\n",
                encoding="utf-8",
            )
            audio = folder / "голос с пробелами.wav"
            audio.write_bytes(b"stub-audio")
            missing = folder / "нет файла.wav"
            requests = [
                {"type": "transcribe", "job_id": "задание-№1", "audio_path": str(audio)},
                {"type": "transcribe", "job_id": "задание-№2", "audio_path": str(missing)},
                {"type": "transcribe", "job_id": "задание-№3", "audio_path": str(audio)},
                {"type": "shutdown"},
            ]
            env = dict(os.environ)
            env["PYTHONPATH"] = str(folder) + os.pathsep + env.get("PYTHONPATH", "")
            # The worker must enforce UTF-8 even if the caller's Python default differs.
            env["PYTHONIOENCODING"] = "cp1251"
            process = subprocess.Popen(
                [sys.executable, str(WORKER), "--model", "tiny", "--model-cache", str(folder), "--offline"],
                stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                text=True, encoding="utf-8", env=env,
            )
            payload = "".join(json.dumps(request, ensure_ascii=False) + "\n" for request in requests)
            try:
                stdout, stderr = process.communicate(payload, timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.communicate()
                self.fail("Python worker did not shut down")
            self.assertEqual(process.returncode, 0, stderr)
            messages = [json.loads(line) for line in stdout.splitlines()]
            self.assertEqual(len(messages), 4, (messages, stderr))
            self.assertEqual(messages[0], {"type": "ready"})
            self.assertEqual(messages[1]["job_id"], "задание-№1")
            self.assertEqual(messages[1]["text"], "Привет мир")
            self.assertEqual(messages[1]["language"], "ru")
            self.assertEqual(messages[2]["job_id"], "задание-№2")
            self.assertIn("error", messages[2])
            self.assertEqual(messages[3]["job_id"], "задание-№3")
            self.assertEqual(messages[3]["text"], "Привет мир")


if __name__ == "__main__":
    unittest.main()
