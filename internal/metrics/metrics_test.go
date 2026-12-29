package metrics

import (
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nir/internal/model"
	"nir/internal/scheduler"
)

func TestBuildAndWrite(t *testing.T) {
	batch, err := scheduler.Plan([]model.Recording{{ID: "a", FilePath: "a.wav", DurationSeconds: 2}}, []model.WorkerState{{ID: 1, Available: true}}, scheduler.RoundRobin)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	job := &batch.Jobs[0].Job
	if err := job.Transition(model.StatusProcessing, start.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := job.Transition(model.StatusCompleted, start.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	meta, rows := Build(batch, Meta{RunID: "test", Mode: "mock", Algorithm: "rr", Workers: 1}, start, start.Add(4*time.Second))
	if meta.MakespanS != 3 || meta.CompletedJobs != 1 || rows[0].ProcessingS != 2 || rows[0].WaitingS <= 0 {
		t.Fatalf("bad metrics: %+v %+v", meta, rows)
	}
	dir := t.TempDir()
	if err := Write(dir, meta, rows); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filepath.Join(dir, "metrics.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	records, err := csv.NewReader(file).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || len(records[0]) != 18 || records[1][6] != "job-000001" {
		t.Fatalf("bad CSV: %v", records)
	}
	data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved Meta
	if err := json.Unmarshal(data, &saved); err != nil || saved.MakespanS != 3 {
		t.Fatalf("bad metadata: %v %+v", err, saved)
	}
	errorsJSON, err := os.ReadFile(filepath.Join(dir, "errors.json"))
	if err != nil || string(errorsJSON) != "[]\n" {
		t.Fatalf("expected empty errors array, got %q: %v", errorsJSON, err)
	}
}

func TestFailedJobRemainsInMetricsAndDoesNotInflateMakespanWithSavingTime(t *testing.T) {
	batch, err := scheduler.Plan(
		[]model.Recording{{ID: "ok", FilePath: "ok.wav", DurationSeconds: 2}, {ID: "bad", FilePath: "bad.wav", DurationSeconds: 3}},
		[]model.WorkerState{{ID: 1, Available: true}}, scheduler.RoundRobin,
	)
	if err != nil {
		t.Fatal(err)
	}
	start := batch.AvailableAt.Add(time.Second)
	first := &batch.Jobs[0].Job
	second := &batch.Jobs[1].Job
	if err := first.Transition(model.StatusProcessing, start); err != nil {
		t.Fatal(err)
	}
	if err := first.Transition(model.StatusCompleted, start.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := second.Transition(model.StatusProcessing, start.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	second.Error = "decoder failed"
	if err := second.Transition(model.StatusFailed, start.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	meta, rows := Build(batch, Meta{RunID: "mixed", Mode: "asr", Algorithm: "rr", Workers: 1}, start, start.Add(10*time.Second))
	if meta.CompletedJobs != 1 || meta.FailedJobs != 1 || meta.MakespanS != 3 || len(rows) != 2 {
		t.Fatalf("failed job or makespan was misreported: %+v %+v", meta, rows)
	}
	if rows[1].Status != model.StatusFailed || rows[1].Error != "decoder failed" || rows[1].WaitingS != 3 || rows[1].ProcessingS != 1 || rows[1].TurnaroundS != 4 {
		t.Fatalf("failed job timing/error was lost: %+v", rows[1])
	}
	if len(meta.WorkerLoads) != 1 || meta.WorkerLoads[0].Jobs != 2 || meta.WorkerLoads[0].AssignedAudioS != 5 || meta.WorkerLoads[0].BusyS != 3 {
		t.Fatalf("worker load omits a failed job: %+v", meta.WorkerLoads)
	}
	dir := t.TempDir()
	if err := Write(dir, meta, rows); err != nil {
		t.Fatal(err)
	}
	errorsJSON, err := os.ReadFile(filepath.Join(dir, "errors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var failures []Row
	if err := json.Unmarshal(errorsJSON, &failures); err != nil || len(failures) != 1 || failures[0].JobID != second.ID || failures[0].Error != "decoder failed" {
		t.Fatalf("errors.json does not contain failed job: %+v, %v", failures, err)
	}
	if err := Write(dir, meta, rows); err == nil {
		t.Fatal("writing metrics twice overwrote an existing run")
	}
}
