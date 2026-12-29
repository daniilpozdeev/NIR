package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"nir/internal/model"
	"nir/internal/scheduler"
	"nir/internal/transcriber"
)

func testRecordings(count int) []model.Recording {
	recordings := make([]model.Recording, count)
	for i := range recordings {
		recordings[i] = model.Recording{ID: string(rune('a' + i)), FilePath: "unused.wav", DurationSeconds: 1}
	}
	return recordings
}

func testWorkers(count int) []model.WorkerState {
	workers := make([]model.WorkerState, count)
	for i := range workers {
		workers[i] = model.WorkerState{ID: i + 1, Available: true}
	}
	return workers
}

func TestMockWorkersOverlapAndEachQueueIsSequential(t *testing.T) {
	batch, err := scheduler.Plan(testRecordings(6), testWorkers(3), scheduler.RoundRobin)
	if err != nil {
		t.Fatal(err)
	}
	factory, err := transcriber.NewMockFactory(250 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	output := os.Getenv("NIR_MOCK_OUTPUT")
	if output == "" {
		output = t.TempDir()
	}
	if err := RunBatch(context.Background(), batch, factory, output); err != nil {
		t.Fatal(err)
	}
	for _, state := range batch.Workers {
		if state.PendingJobs != 0 || state.PendingAudioSeconds != 0 {
			t.Fatalf("worker %d still has pending work: %+v", state.ID, state)
		}
		queue := batch.Queues[state.ID]
		if len(queue) != 2 || queue[0].Job.FinishedAt.After(*queue[1].Job.StartedAt) {
			t.Fatalf("worker %d did not process its own queue sequentially", state.ID)
		}
	}
	first := batch.Queues[1][0].Job
	second := batch.Queues[2][0].Job
	if !first.StartedAt.Before(*second.FinishedAt) || !second.StartedAt.Before(*first.FinishedAt) {
		t.Fatal("workers did not overlap in time")
	}
	for _, assigned := range batch.Jobs {
		if assigned.Job.Status != model.StatusCompleted {
			t.Fatalf("job %s did not complete", assigned.Job.ID)
		}
		folder := filepath.Join(output, assigned.Job.ID)
		data, err := os.ReadFile(filepath.Join(folder, "result.json"))
		if err != nil {
			t.Fatal(err)
		}
		var result SavedResult
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		text, err := os.ReadFile(filepath.Join(folder, "transcript.txt"))
		if err != nil || result.Mode != "mock" || !strings.Contains(string(text), assigned.Recording.ID) {
			t.Fatalf("job %s output is incomplete: %v", assigned.Job.ID, err)
		}
	}
}

func TestMockSingleWorker(t *testing.T) {
	batch, err := scheduler.Plan(testRecordings(2), testWorkers(1), scheduler.LeastWorkload)
	if err != nil {
		t.Fatal(err)
	}
	factory, err := transcriber.NewMockFactory(10 * time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := RunBatch(context.Background(), batch, factory, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if batch.Jobs[0].Job.Status != model.StatusCompleted || batch.Jobs[1].Job.Status != model.StatusCompleted {
		t.Fatal("single mock worker did not finish its queue")
	}
}

func TestCancelledBatchRecordsAllFailuresWithoutPendingWork(t *testing.T) {
	batch, err := scheduler.Plan(testRecordings(7), testWorkers(3), scheduler.LeastWorkload)
	if err != nil {
		t.Fatal(err)
	}
	factory, err := transcriber.NewMockFactory(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	output := t.TempDir()
	if err := RunBatch(ctx, batch, factory, output); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation to be reported, got %v", err)
	}
	for _, assigned := range batch.Jobs {
		if assigned.Job.Status != model.StatusFailed || assigned.Job.Error == "" {
			t.Fatalf("cancelled job was not recorded as failed: %+v", assigned.Job)
		}
		folder := filepath.Join(output, assigned.Job.ID)
		if _, err := os.Stat(filepath.Join(folder, "result.json")); err != nil {
			t.Fatalf("failed job lacks result.json: %v", err)
		}
		if _, err := os.Stat(filepath.Join(folder, "transcript.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cancelled job unexpectedly has a transcript: %v", err)
		}
	}
	for _, state := range batch.Workers {
		if state.PendingJobs != 0 || state.PendingAudioSeconds != 0 {
			t.Fatalf("worker %d still has pending work: %+v", state.ID, state)
		}
	}
}

type selectiveTranscriber struct{}

func (s *selectiveTranscriber) Transcribe(_ context.Context, _ string, recording model.Recording) (transcriber.Result, error) {
	if recording.ID == "b" {
		return transcriber.Result{}, errors.New("bad audio")
	}
	return transcriber.Result{Text: "recognized " + recording.ID, Mode: "mock"}, nil
}

func (s *selectiveTranscriber) Close() error { return nil }

func TestJobErrorDoesNotStopRemainingJobs(t *testing.T) {
	batch, err := scheduler.Plan(testRecordings(3), testWorkers(1), scheduler.RoundRobin)
	if err != nil {
		t.Fatal(err)
	}
	output := t.TempDir()
	factory := transcriber.Factory(func(context.Context, int) (transcriber.Transcriber, error) {
		return &selectiveTranscriber{}, nil
	})
	if err := RunBatch(context.Background(), batch, factory, output); err == nil {
		t.Fatal("the failed job was not reported")
	}
	want := []model.JobStatus{model.StatusCompleted, model.StatusFailed, model.StatusCompleted}
	for index, assigned := range batch.Jobs {
		if assigned.Job.Status != want[index] {
			t.Fatalf("job %d status: %s", index, assigned.Job.Status)
		}
	}
	data, err := os.ReadFile(filepath.Join(output, batch.Jobs[1].Job.ID, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var failed SavedResult
	if err := json.Unmarshal(data, &failed); err != nil || failed.Job.Error == "" || failed.Transcript != nil {
		t.Fatalf("failed job output: %+v, %v", failed, err)
	}
	if _, err := os.Stat(filepath.Join(output, batch.Jobs[2].Job.ID, "transcript.txt")); err != nil {
		t.Fatalf("the last valid job was not saved: %v", err)
	}
}

func TestWorkerStartupFailureDoesNotStopOtherWorker(t *testing.T) {
	batch, err := scheduler.Plan(testRecordings(2), testWorkers(2), scheduler.RoundRobin)
	if err != nil {
		t.Fatal(err)
	}
	mockFactory, err := transcriber.NewMockFactory(0)
	if err != nil {
		t.Fatal(err)
	}
	factory := transcriber.Factory(func(_ context.Context, workerID int) (transcriber.Transcriber, error) {
		if workerID == 1 {
			return nil, errors.New("startup failed")
		}
		return mockFactory(context.Background(), workerID)
	})
	if err := RunBatch(context.Background(), batch, factory, t.TempDir()); err == nil {
		t.Fatal("startup failure was not reported")
	}
	if got := []model.JobStatus{batch.Jobs[0].Job.Status, batch.Jobs[1].Job.Status}; !reflect.DeepEqual(got, []model.JobStatus{model.StatusFailed, model.StatusCompleted}) {
		t.Fatalf("job statuses: %v", got)
	}
	if batch.Workers[0].Available || batch.Workers[0].PendingJobs != 0 || batch.Workers[1].PendingJobs != 0 {
		t.Fatal("worker states were not updated after startup failure")
	}
}

func TestExistingResultIsNeverOverwritten(t *testing.T) {
	batch, err := scheduler.Plan(testRecordings(1), testWorkers(1), scheduler.RoundRobin)
	if err != nil {
		t.Fatal(err)
	}
	output := t.TempDir()
	existing := filepath.Join(output, batch.Jobs[0].Job.ID)
	if err := os.Mkdir(existing, 0755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(existing, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	factory, _ := transcriber.NewMockFactory(0)
	if err := RunBatch(context.Background(), batch, factory, output); err == nil {
		t.Fatal("existing output was not reported")
	}
	content, err := os.ReadFile(sentinel)
	if err != nil || string(content) != "keep" || batch.Jobs[0].Job.Status != model.StatusFailed {
		t.Fatalf("existing result changed: %q, %v", content, err)
	}
}

func TestRealASRSmoke(t *testing.T) {
	if os.Getenv("NIR_ASR_SMOKE") != "1" {
		t.Skip("set NIR_ASR_SMOKE=1 to run the local model")
	}
	workerCount := 1
	if raw := os.Getenv("NIR_ASR_WORKERS"); raw != "" {
		var err error
		workerCount, err = strconv.Atoi(raw)
		if err != nil || workerCount < 1 || workerCount > 3 {
			t.Fatalf("NIR_ASR_WORKERS must be 1, 2, or 3: %q", raw)
		}
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	python := filepath.Join(root, ".venv", "Scripts", "python.exe")
	if runtime.GOOS != "windows" {
		python = filepath.Join(root, ".venv", "bin", "python")
	}
	audio := filepath.Join(root, "audio", "ruslan-01.wav")
	if _, err := os.Stat(python); err != nil {
		t.Fatalf("Python environment missing: %v", err)
	}
	if _, err := os.Stat(audio); err != nil {
		t.Fatalf("test audio missing: %v", err)
	}
	recordings := []model.Recording{
		{ID: "valid-1", FilePath: audio, DurationSeconds: 3.92},
		{ID: "invalid", FilePath: filepath.Join(root, "audio", "missing-stage3.wav"), DurationSeconds: 1},
		{ID: "valid-2", FilePath: audio, DurationSeconds: 3.92},
	}
	want := []model.JobStatus{model.StatusCompleted, model.StatusFailed, model.StatusCompleted}
	validIndices := []int{0, 2}
	if workerCount > 1 {
		recordings = []model.Recording{
			{ID: "valid-1", FilePath: audio, DurationSeconds: 3.92},
			{ID: "valid-2", FilePath: audio, DurationSeconds: 3.92},
			{ID: "invalid", FilePath: filepath.Join(root, "audio", "missing-stage3.wav"), DurationSeconds: 1},
			{ID: "valid-3", FilePath: audio, DurationSeconds: 3.92},
		}
		want = []model.JobStatus{model.StatusCompleted, model.StatusCompleted, model.StatusFailed, model.StatusCompleted}
		validIndices = []int{0, 1, 3}
	}
	batch, err := scheduler.Plan(recordings, testWorkers(workerCount), scheduler.RoundRobin)
	if err != nil {
		t.Fatal(err)
	}
	factory, err := transcriber.NewPythonFactory(transcriber.PythonConfig{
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
	output := os.Getenv("NIR_ASR_OUTPUT")
	if output == "" {
		output = t.TempDir()
	}
	if err := RunBatch(ctx, batch, factory, output); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("expected only the missing file to fail: %v", err)
	}
	for index, assigned := range batch.Jobs {
		if assigned.Job.Status != want[index] {
			t.Fatalf("job %d status: %s", index, assigned.Job.Status)
		}
	}
	for _, index := range validIndices {
		text, err := os.ReadFile(filepath.Join(output, batch.Jobs[index].Job.ID, "transcript.txt"))
		if err != nil || !strings.Contains(string(text), "октябре") {
			t.Fatalf("real ASR output missing for job %d: %q, %v", index, text, err)
		}
	}
}
