package model

import (
	"fmt"
	"strings"
	"time"
)

// Recording describes one whole audio file. DurationSeconds is a workload proxy.
type Recording struct {
	ID              string  `json:"id"`
	FilePath        string  `json:"file_path"`
	DurationSeconds float64 `json:"duration_s"`
}

type JobStatus string

const (
	StatusCreated    JobStatus = "CREATED"
	StatusQueued     JobStatus = "QUEUED"
	StatusAssigned   JobStatus = "ASSIGNED"
	StatusProcessing JobStatus = "PROCESSING"
	StatusCompleted  JobStatus = "COMPLETED"
	StatusFailed     JobStatus = "FAILED"
)

// Job records the assignment and lifecycle of a recording.
type Job struct {
	ID           string     `json:"id"`
	RecordingID  string     `json:"recording_id"`
	Status       JobStatus  `json:"status"`
	RegisteredAt time.Time  `json:"registered_at"`
	QueuedAt     *time.Time `json:"queued_at,omitempty"`
	AssignedAt   *time.Time `json:"assigned_at,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	WorkerID     int        `json:"worker_id,omitempty"`
	Algorithm    string     `json:"algorithm,omitempty"`
	Error        string     `json:"error,omitempty"`
}

// Transition enforces the lifecycle; a failed job must contain an error message.
func (j *Job) Transition(next JobStatus, at time.Time) error {
	if at.IsZero() {
		return fmt.Errorf("transition time must be set")
	}
	var previous time.Time
	switch j.Status {
	case StatusCreated:
		if next != StatusQueued {
			return fmt.Errorf("invalid transition %s -> %s", j.Status, next)
		}
		previous = j.RegisteredAt
	case StatusQueued:
		if next != StatusAssigned {
			return fmt.Errorf("invalid transition %s -> %s", j.Status, next)
		}
		if j.WorkerID <= 0 || j.Algorithm == "" {
			return fmt.Errorf("assignment requires a worker and algorithm")
		}
		if j.QueuedAt == nil {
			return fmt.Errorf("queued time is missing")
		}
		previous = *j.QueuedAt
	case StatusAssigned:
		if next != StatusProcessing {
			return fmt.Errorf("invalid transition %s -> %s", j.Status, next)
		}
		if j.AssignedAt == nil {
			return fmt.Errorf("assigned time is missing")
		}
		previous = *j.AssignedAt
	case StatusProcessing:
		if next != StatusCompleted && next != StatusFailed {
			return fmt.Errorf("invalid transition %s -> %s", j.Status, next)
		}
		if next == StatusFailed && strings.TrimSpace(j.Error) == "" {
			return fmt.Errorf("failed job requires an error message")
		}
		if j.StartedAt == nil {
			return fmt.Errorf("started time is missing")
		}
		previous = *j.StartedAt
	default:
		return fmt.Errorf("invalid transition %s -> %s", j.Status, next)
	}
	if previous.IsZero() || at.Before(previous) {
		return fmt.Errorf("transition time precedes the previous state")
	}
	stamp := at
	switch next {
	case StatusQueued:
		j.QueuedAt = &stamp
	case StatusAssigned:
		j.AssignedAt = &stamp
	case StatusProcessing:
		j.StartedAt = &stamp
	case StatusCompleted, StatusFailed:
		j.FinishedAt = &stamp
	}
	j.Status = next
	return nil
}

// WorkerState is owned by the dispatcher while jobs are assigned.
type WorkerState struct {
	ID                  int     `json:"id"`
	PendingJobs         int     `json:"pending_jobs"`
	PendingAudioSeconds float64 `json:"pending_audio_s"`
	Available           bool    `json:"available"`
}

type Transcript struct {
	JobID       string    `json:"job_id"`
	RecordingID string    `json:"recording_id"`
	Text        string    `json:"text"`
	Language    string    `json:"language,omitempty"`
	GeneratedAt time.Time `json:"generated_at"`
}
