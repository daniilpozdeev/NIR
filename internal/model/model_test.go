package model

import (
	"testing"
	"time"
)

func TestJobLifecycleAndFailureMessage(t *testing.T) {
	start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	job := Job{ID: "job-1", RecordingID: "recording-1", Status: StatusCreated, RegisteredAt: start}
	if err := job.Transition(StatusProcessing, start); err == nil {
		t.Fatal("created job entered processing directly")
	}
	if err := job.Transition(StatusQueued, start.Add(-time.Second)); err == nil {
		t.Fatal("transition before registration was accepted")
	}
	if err := job.Transition(StatusQueued, start); err != nil {
		t.Fatal(err)
	}
	if err := job.Transition(StatusAssigned, start); err == nil {
		t.Fatal("assignment without worker was accepted")
	}
	job.WorkerID, job.Algorithm = 2, "rr"
	if err := job.Transition(StatusAssigned, start.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := job.Transition(StatusProcessing, start.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := job.Transition(StatusFailed, start.Add(3*time.Second)); err == nil {
		t.Fatal("failure without an error message was accepted")
	}
	job.Error = "audio cannot be decoded"
	if err := job.Transition(StatusFailed, start.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if job.Status != StatusFailed || job.FinishedAt == nil || job.Error == "" {
		t.Fatalf("failure was not recorded: %+v", job)
	}
	if err := job.Transition(StatusCompleted, start.Add(4*time.Second)); err == nil {
		t.Fatal("terminal job was changed")
	}
}

func TestMalformedJobDoesNotPanic(t *testing.T) {
	job := Job{Status: StatusQueued, WorkerID: 1, Algorithm: "rr"}
	if err := job.Transition(StatusAssigned, time.Now()); err == nil {
		t.Fatal("missing queued time was accepted")
	}
}
