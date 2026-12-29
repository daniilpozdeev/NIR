package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nir/internal/model"
	"nir/internal/scheduler"
	"nir/internal/transcriber"
)

// SavedResult is written separately for every JobID, including failed jobs.
type SavedResult struct {
	Mode       string            `json:"mode,omitempty"`
	Recording  model.Recording   `json:"recording"`
	Job        model.Job         `json:"job"`
	Transcript *model.Transcript `json:"transcript,omitempty"`
}

// RunBatch executes each worker queue sequentially, with one goroutine per queue.
// The caller must not read or modify batch while RunBatch is running.
func RunBatch(ctx context.Context, batch *scheduler.Batch, factory transcriber.Factory, outputRoot string) error {
	if batch == nil || factory == nil || strings.TrimSpace(outputRoot) == "" {
		return fmt.Errorf("batch, transcriber factory, and output directory are required")
	}
	if err := os.MkdirAll(outputRoot, 0755); err != nil {
		return err
	}
	errCh := make(chan error, len(batch.Jobs)+len(batch.Workers))
	var wait sync.WaitGroup
	for index := range batch.Workers {
		state := &batch.Workers[index]
		queue := batch.Queues[state.ID]
		if len(queue) == 0 {
			continue
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			runQueue(ctx, state, queue, factory, outputRoot, errCh)
		}()
	}
	wait.Wait()
	close(errCh)
	var failures []error
	for err := range errCh {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func runQueue(ctx context.Context, state *model.WorkerState, queue []*scheduler.ScheduledJob, factory transcriber.Factory, outputRoot string, errCh chan<- error) {
	instance, startupErr := factory(ctx, state.ID)
	if startupErr == nil && instance == nil {
		startupErr = fmt.Errorf("transcriber factory returned nil")
	}
	if startupErr != nil {
		state.Available = false
		for _, assigned := range queue {
			errCh <- failJob(assigned, fmt.Errorf("start worker %d: %w", state.ID, startupErr), outputRoot)
			finishAssignment(state, assigned.Recording.DurationSeconds)
		}
		return
	}
	defer func() {
		if err := instance.Close(); err != nil {
			errCh <- fmt.Errorf("close worker %d: %w", state.ID, err)
		}
	}()
	for _, assigned := range queue {
		if err := executeJob(ctx, assigned, instance, outputRoot); err != nil {
			errCh <- fmt.Errorf("job %s: %w", assigned.Job.ID, err)
		}
		finishAssignment(state, assigned.Recording.DurationSeconds)
	}
}

func executeJob(ctx context.Context, assigned *scheduler.ScheduledJob, instance transcriber.Transcriber, outputRoot string) error {
	if err := assigned.Job.Transition(model.StatusProcessing, time.Now()); err != nil {
		return err
	}
	result, err := instance.Transcribe(ctx, assigned.Job.ID, assigned.Recording)
	if err != nil {
		return failJob(assigned, err, outputRoot)
	}
	transcript := &model.Transcript{
		JobID:       assigned.Job.ID,
		RecordingID: assigned.Recording.ID,
		Text:        result.Text,
		Language:    result.Language,
		GeneratedAt: time.Now(),
	}
	completed := assigned.Job
	if err := completed.Transition(model.StatusCompleted, time.Now()); err != nil {
		return failJob(assigned, err, outputRoot)
	}
	if err := saveResult(outputRoot, SavedResult{Mode: result.Mode, Recording: assigned.Recording, Job: completed, Transcript: transcript}); err != nil {
		return failJob(assigned, fmt.Errorf("save transcript: %w", err), outputRoot)
	}
	assigned.Job = completed
	return nil
}

func failJob(assigned *scheduler.ScheduledJob, cause error, outputRoot string) error {
	if assigned.Job.Status == model.StatusAssigned {
		if err := assigned.Job.Transition(model.StatusProcessing, time.Now()); err != nil {
			return errors.Join(cause, err)
		}
	}
	assigned.Job.Error = cause.Error()
	if err := assigned.Job.Transition(model.StatusFailed, time.Now()); err != nil {
		return errors.Join(cause, err)
	}
	saveErr := saveResult(outputRoot, SavedResult{Recording: assigned.Recording, Job: assigned.Job})
	return errors.Join(cause, saveErr)
}

func finishAssignment(state *model.WorkerState, duration float64) {
	state.PendingJobs--
	state.PendingAudioSeconds -= duration
	if state.PendingJobs == 0 {
		state.PendingAudioSeconds = 0
	}
}

func saveResult(outputRoot string, result SavedResult) error {
	jobID := result.Job.ID
	if jobID == "" || jobID == "." || jobID == ".." || filepath.Base(jobID) != jobID {
		return fmt.Errorf("invalid JobID for output path: %q", jobID)
	}
	jobDir := filepath.Join(outputRoot, jobID)
	if err := os.Mkdir(jobDir, 0755); err != nil {
		return err // An existing directory is never overwritten.
	}
	saved := false
	defer func() {
		if !saved {
			_ = os.Remove(filepath.Join(jobDir, "result.json"))
			_ = os.Remove(filepath.Join(jobDir, "transcript.txt"))
			_ = os.Remove(jobDir) // Remove only the new empty directory.
		}
	}()
	if result.Transcript != nil {
		if err := os.WriteFile(filepath.Join(jobDir, "transcript.txt"), []byte(result.Transcript.Text+"\n"), 0644); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(jobDir, "result.json"), append(data, '\n'), 0644); err != nil {
		return err
	}
	saved = true
	return nil
}
