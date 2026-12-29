package scheduler

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"nir/internal/model"
)

type Algorithm string

const (
	RoundRobin    Algorithm = "rr"
	LeastQueue    Algorithm = "least-queue"
	LeastWorkload Algorithm = "least-workload"
)

var (
	ErrInvalidAlgorithm   = errors.New("invalid scheduling algorithm")
	ErrNoAvailableWorkers = errors.New("no available workers")
)

// ScheduledJob is shared by the input-order list and exactly one worker queue.
type ScheduledJob struct {
	Recording model.Recording
	Job       model.Job
}

// Batch is a complete, ordered assignment plan. No worker starts in this stage.
type Batch struct {
	Algorithm   Algorithm
	AvailableAt time.Time
	Jobs        []*ScheduledJob
	Workers     []model.WorkerState
	Queues      map[int][]*ScheduledJob
}

// Plan assigns a finite batch in input order before any parallel execution.
// The input slices are not modified. Worker IDs determine stable tie breaks.
func Plan(recordings []model.Recording, workers []model.WorkerState, algorithm Algorithm) (*Batch, error) {
	if !validAlgorithm(algorithm) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidAlgorithm, algorithm)
	}
	states, err := validateWorkers(workers)
	if err != nil {
		return nil, err
	}
	if err := validateRecordings(recordings); err != nil {
		return nil, err
	}
	if len(recordings) > 0 && !hasAvailableWorker(states) {
		return nil, ErrNoAvailableWorkers
	}

	batch := &Batch{
		Algorithm:   algorithm,
		AvailableAt: time.Now(),
		Jobs:        make([]*ScheduledJob, 0, len(recordings)),
		Workers:     states,
		Queues:      make(map[int][]*ScheduledJob, len(states)),
	}
	for _, worker := range states {
		batch.Queues[worker.ID] = nil
	}

	nextRR := 0
	for index, recording := range recordings {
		job := model.Job{
			ID:           fmt.Sprintf("job-%06d", index+1),
			RecordingID:  recording.ID,
			Status:       model.StatusCreated,
			RegisteredAt: batch.AvailableAt,
		}
		if err := job.Transition(model.StatusQueued, batch.AvailableAt); err != nil {
			return nil, err
		}

		workerIndex := chooseWorker(states, algorithm, &nextRR)
		if workerIndex < 0 {
			return nil, ErrNoAvailableWorkers
		}
		worker := &states[workerIndex]
		job.WorkerID = worker.ID
		job.Algorithm = string(algorithm)
		if err := job.Transition(model.StatusAssigned, time.Now()); err != nil {
			return nil, err
		}
		newLoad := worker.PendingAudioSeconds + recording.DurationSeconds
		if math.IsInf(newLoad, 0) {
			return nil, fmt.Errorf("assigned audio duration overflows for worker %d", worker.ID)
		}
		worker.PendingJobs++
		worker.PendingAudioSeconds = newLoad
		assigned := &ScheduledJob{Recording: recording, Job: job}
		batch.Jobs = append(batch.Jobs, assigned)
		batch.Queues[worker.ID] = append(batch.Queues[worker.ID], assigned)
	}
	return batch, nil
}

func validAlgorithm(algorithm Algorithm) bool {
	switch algorithm {
	case RoundRobin, LeastQueue, LeastWorkload:
		return true
	default:
		return false
	}
}

func chooseWorker(states []model.WorkerState, algorithm Algorithm, nextRR *int) int {
	switch algorithm {
	case RoundRobin:
		return chooseRoundRobin(states, nextRR)
	case LeastQueue:
		return chooseLeastQueue(states)
	case LeastWorkload:
		return chooseLeastWorkload(states)
	default:
		return -1
	}
}

func validateWorkers(workers []model.WorkerState) ([]model.WorkerState, error) {
	states := append([]model.WorkerState(nil), workers...)
	seen := make(map[int]bool, len(states))
	for _, worker := range states {
		if worker.ID <= 0 {
			return nil, fmt.Errorf("worker ID must be positive: %d", worker.ID)
		}
		if seen[worker.ID] {
			return nil, fmt.Errorf("duplicate worker ID: %d", worker.ID)
		}
		seen[worker.ID] = true
		if worker.PendingJobs != 0 || worker.PendingAudioSeconds != 0 {
			return nil, fmt.Errorf("worker %d must start with an empty queue", worker.ID)
		}
	}
	sort.Slice(states, func(i, j int) bool { return states[i].ID < states[j].ID })
	return states, nil
}

func validateRecordings(recordings []model.Recording) error {
	seen := make(map[string]bool, len(recordings))
	for index, recording := range recordings {
		if strings.TrimSpace(recording.ID) == "" {
			return fmt.Errorf("recording %d has an empty ID", index+1)
		}
		if seen[recording.ID] {
			return fmt.Errorf("duplicate recording ID: %q", recording.ID)
		}
		seen[recording.ID] = true
		if strings.TrimSpace(recording.FilePath) == "" {
			return fmt.Errorf("recording %q has an empty file path", recording.ID)
		}
		if recording.DurationSeconds <= 0 || math.IsNaN(recording.DurationSeconds) || math.IsInf(recording.DurationSeconds, 0) {
			return fmt.Errorf("recording %q has an invalid duration", recording.ID)
		}
	}
	return nil
}

func hasAvailableWorker(states []model.WorkerState) bool {
	for _, worker := range states {
		if worker.Available {
			return true
		}
	}
	return false
}
