package transcriber

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nir/internal/model"
)

func fakePythonConfig(t *testing.T, source string) PythonConfig {
	t.Helper()
	python, err := exec.LookPath("python")
	if err != nil {
		t.Skip("Python is not installed")
	}
	script := filepath.Join(t.TempDir(), "fake_worker.py")
	if err := os.WriteFile(script, []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	return PythonConfig{
		Python:          python,
		Script:          script,
		Model:           "unused",
		CPUThreads:      1,
		BeamSize:        1,
		ModelCache:      t.TempDir(),
		Offline:         true,
		StartupTimeout:  3 * time.Second,
		JobTimeout:      2 * time.Second,
		ShutdownTimeout: 2 * time.Second,
	}
}

const fakeWorker = `import json, os, sys, time
print(json.dumps({"type": "ready"}), flush=True)
for line in sys.stdin:
    request = json.loads(line)
    if request["type"] == "shutdown":
        break
    if request["audio_path"] == "slow":
        time.sleep(2)
    if request["audio_path"] == "bad":
        response = {"type": "result", "job_id": request["job_id"], "error": "bad audio"}
    else:
        response = {"type": "result", "job_id": request["job_id"], "text": str(os.getpid()), "language": "ru"}
    print(json.dumps(response), flush=True)
`

func TestPythonProtocolReusesProcessAndSurvivesJobError(t *testing.T) {
	config := fakePythonConfig(t, fakeWorker)
	factory, err := NewPythonFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := factory(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	first, err := instance.Transcribe(context.Background(), "job-1", model.Recording{FilePath: "good"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := instance.Transcribe(context.Background(), "job-2", model.Recording{FilePath: "bad"}); err == nil || !strings.Contains(err.Error(), "bad audio") {
		t.Fatalf("job error was not returned: %v", err)
	}
	last, err := instance.Transcribe(context.Background(), "job-3", model.Recording{FilePath: "good"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Text == "" || first.Text != last.Text || first.Mode != "asr" || last.Language != "ru" {
		t.Fatalf("process was not reused: first=%+v last=%+v", first, last)
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPythonJobTimeoutStopsProcess(t *testing.T) {
	config := fakePythonConfig(t, fakeWorker)
	config.JobTimeout = 100 * time.Millisecond
	factory, err := NewPythonFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := factory(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = instance.Transcribe(context.Background(), "job-1", model.Recording{FilePath: "slow"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected timeout, got %v", err)
	}
	if _, err := instance.Transcribe(context.Background(), "job-2", model.Recording{FilePath: "good"}); err == nil {
		t.Fatal("a stopped Python process accepted another job")
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPythonStartupTimeout(t *testing.T) {
	config := fakePythonConfig(t, "import time\ntime.sleep(2)\nprint('{\"type\":\"ready\"}', flush=True)\n")
	config.StartupTimeout = 100 * time.Millisecond
	factory, err := NewPythonFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := factory(context.Background(), 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected startup timeout, got %v", err)
	}
}

func TestPythonHandshakeRejectsInvalidReadyAndEarlyExit(t *testing.T) {
	cases := []struct {
		name   string
		source string
		want   string
	}{
		{"wrong message", "print('{\"type\":\"result\"}', flush=True)\n", "unexpected message"},
		{"malformed JSON", "print('not JSON', flush=True)\n", "invalid Python JSON"},
		{"exits before READY", "raise SystemExit(0)\n", "EOF"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			factory, err := NewPythonFactory(fakePythonConfig(t, test.source))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := factory(context.Background(), 1); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q handshake error, got %v", test.want, err)
			}
		})
	}
}

func TestPythonRejectsMismatchedJobAndMalformedResult(t *testing.T) {
	cases := []struct {
		name   string
		answer string
		want   string
	}{
		{"wrong job ID", `print(json.dumps({"type":"result", "job_id":"another-job", "text":"wrong"}), flush=True)`, "does not match"},
		{"invalid JSON", `print('not JSON', flush=True)`, "invalid Python JSON"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			source := "import json, sys\nprint('{\"type\":\"ready\"}', flush=True)\nfor line in sys.stdin:\n    request = json.loads(line)\n    if request['type'] == 'shutdown': break\n    " + test.answer + "\n"
			factory, err := NewPythonFactory(fakePythonConfig(t, source))
			if err != nil {
				t.Fatal(err)
			}
			instance, err := factory(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := instance.Transcribe(context.Background(), "expected-job", model.Recording{FilePath: "unused"}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected %q error, got %v", test.want, err)
			}
			if _, err := instance.Transcribe(context.Background(), "next-job", model.Recording{FilePath: "unused"}); err == nil {
				t.Fatal("protocol violation did not make the process unavailable")
			}
			if err := instance.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPythonProtocolPreservesUnicodePathAndJobID(t *testing.T) {
	source := `import json, sys
print('{"type":"ready"}', flush=True)
for line in sys.stdin:
    request = json.loads(line)
    if request["type"] == "shutdown": break
    print(json.dumps({"type":"result", "job_id":request["job_id"], "text":request["audio_path"], "language":"ru"}), flush=True)
`
	factory, err := NewPythonFactory(fakePythonConfig(t, source))
	if err != nil {
		t.Fatal(err)
	}
	instance, err := factory(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	path := `C:\записи с пробелами\пример.wav`
	result, err := instance.Transcribe(context.Background(), "задание-№1", model.Recording{FilePath: path})
	if err != nil || result.Text != path || result.Language != "ru" {
		t.Fatalf("Unicode JSON Lines roundtrip failed: %+v, %v", result, err)
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPythonShutdownTimeoutKillsUnresponsiveProcess(t *testing.T) {
	source := "import json,sys,time\nprint('{\"type\":\"ready\"}', flush=True)\nfor line in sys.stdin:\n    if json.loads(line)['type'] == 'shutdown': time.sleep(2)\n"
	config := fakePythonConfig(t, source)
	config.ShutdownTimeout = 100 * time.Millisecond
	factory, err := NewPythonFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := factory(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.Close(); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected shutdown timeout, got %v", err)
	}
	if err := instance.Close(); err != nil {
		t.Fatalf("closing a stopped process must be idempotent: %v", err)
	}
}

func TestRealASRUnicodeProtocolSmoke(t *testing.T) {
	if os.Getenv("NIR_ASR_SMOKE") != "1" {
		t.Skip("set NIR_ASR_SMOKE=1 to run the local model")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	python := filepath.Join(root, ".venv", "Scripts", "python.exe")
	if runtime.GOOS != "windows" {
		python = filepath.Join(root, ".venv", "bin", "python")
	}
	sample, err := os.ReadFile(filepath.Join(root, "audio", "ruslan-01.wav"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "запись с пробелами.wav")
	if err := os.WriteFile(path, sample, 0644); err != nil {
		t.Fatal(err)
	}
	factory, err := NewPythonFactory(PythonConfig{
		Python: python, Script: filepath.Join(root, "asr", "worker.py"), Model: "tiny",
		CPUThreads: 1, ComputeType: "int8", Language: "ru", BeamSize: 1,
		ModelCache: filepath.Join(root, ".models"), Offline: true,
		StartupTimeout: 30 * time.Second, JobTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	instance, err := factory(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	result, transcribeErr := instance.Transcribe(ctx, "задание-№1", model.Recording{FilePath: path})
	closeErr := instance.Close()
	if transcribeErr != nil || closeErr != nil || result.Text == "" || result.Language != "ru" || result.Mode != "asr" {
		t.Fatalf("real Unicode ASR protocol failed: %+v, transcribe=%v, close=%v", result, transcribeErr, closeErr)
	}
}
