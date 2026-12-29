package scheduler

import (
	"errors"
	"math"
	"math/rand"
	"reflect"
	"testing"

	"nir/internal/model"
)

func recordings(durations ...float64) []model.Recording {
	result := make([]model.Recording, len(durations))
	for index, duration := range durations {
		result[index] = model.Recording{
			ID:              string(rune('a' + index)),
			FilePath:        string(rune('a'+index)) + ".wav",
			DurationSeconds: duration,
		}
	}
	return result
}

func availableWorkers(ids ...int) []model.WorkerState {
	result := make([]model.WorkerState, len(ids))
	for index, id := range ids {
		result[index] = model.WorkerState{ID: id, Available: true}
	}
	return result
}

func queueRecordingIDs(batch *Batch, workerID int) []string {
	ids := make([]string, 0, len(batch.Queues[workerID]))
	for _, assigned := range batch.Queues[workerID] {
		ids = append(ids, assigned.Recording.ID)
	}
	return ids
}

func TestPlanAlgorithmsOnUnevenDurations(t *testing.T) {
	cases := []struct {
		algorithm Algorithm
		first     []string
		second    []string
	}{
		{RoundRobin, []string{"a", "c"}, []string{"b", "d"}},
		{LeastQueue, []string{"a", "c"}, []string{"b", "d"}},
		{LeastWorkload, []string{"a"}, []string{"b", "c", "d"}},
	}
	for _, test := range cases {
		t.Run(string(test.algorithm), func(t *testing.T) {
			batch, err := Plan(recordings(10, 1, 1, 1), availableWorkers(2, 1), test.algorithm)
			if err != nil {
				t.Fatal(err)
			}
			if got := queueRecordingIDs(batch, 1); !reflect.DeepEqual(got, test.first) {
				t.Errorf("worker 1: got %v, want %v", got, test.first)
			}
			if got := queueRecordingIDs(batch, 2); !reflect.DeepEqual(got, test.second) {
				t.Errorf("worker 2: got %v, want %v", got, test.second)
			}
		})
	}
}

func TestSelectorsUseTheSpecifiedMetricAndLowestIDOnTies(t *testing.T) {
	queueStates := []model.WorkerState{
		{ID: 3, Available: true, PendingJobs: 1, PendingAudioSeconds: 100},
		{ID: 2, Available: true, PendingJobs: 1, PendingAudioSeconds: 2},
		{ID: 1, Available: true, PendingJobs: 3, PendingAudioSeconds: 0},
	}
	if index := chooseLeastQueue(queueStates); index != 1 {
		t.Fatalf("least-queue chose worker %d; want worker 2", queueStates[index].ID)
	}
	workloadStates := []model.WorkerState{
		{ID: 3, Available: true, PendingJobs: 0, PendingAudioSeconds: 2},
		{ID: 2, Available: true, PendingJobs: 4, PendingAudioSeconds: 2},
		{ID: 1, Available: true, PendingJobs: 8, PendingAudioSeconds: 9},
	}
	if index := chooseLeastWorkload(workloadStates); index != 1 {
		t.Fatalf("least-workload chose worker %d; want worker 2", workloadStates[index].ID)
	}
	workloadStates[0].PendingAudioSeconds = 1
	if index := chooseLeastWorkload(workloadStates); index != 0 {
		t.Fatal("least-workload did not choose the minimum duration")
	}
}

func TestUnavailableAndSingleWorker(t *testing.T) {
	workers := []model.WorkerState{{ID: 1, Available: false}, {ID: 2, Available: true}}
	for _, algorithm := range []Algorithm{RoundRobin, LeastQueue, LeastWorkload} {
		batch, err := Plan(recordings(2, 3, 4), workers, algorithm)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Queues[1]) != 0 || len(batch.Queues[2]) != 3 {
			t.Fatalf("algorithm %s assigned an unavailable worker", algorithm)
		}
	}
	batch, err := Plan(recordings(2, 3), availableWorkers(7), LeastWorkload)
	if err != nil || len(batch.Queues[7]) != 2 {
		t.Fatalf("single worker: batch=%v, err=%v", batch, err)
	}
}

func TestEmptyBatchAndNoAvailableWorkers(t *testing.T) {
	empty, err := Plan(nil, nil, RoundRobin)
	if err != nil || len(empty.Jobs) != 0 {
		t.Fatalf("empty batch: batch=%v, err=%v", empty, err)
	}
	if _, err := Plan(recordings(1), nil, RoundRobin); !errors.Is(err, ErrNoAvailableWorkers) {
		t.Fatalf("zero workers: %v", err)
	}
	if _, err := Plan(recordings(1), []model.WorkerState{{ID: 1}}, LeastQueue); !errors.Is(err, ErrNoAvailableWorkers) {
		t.Fatalf("all workers unavailable: %v", err)
	}
	empty, err = Plan(nil, availableWorkers(1, 2), LeastWorkload)
	if err != nil || len(empty.Queues) != 2 || len(empty.Jobs) != 0 {
		t.Fatalf("empty batch with workers: batch=%v, err=%v", empty, err)
	}
}

func TestInvalidInput(t *testing.T) {
	badRecordings := [][]model.Recording{
		recordings(0), recordings(-1), recordings(math.NaN()), recordings(math.Inf(1)),
		{{ID: "", FilePath: "a.wav", DurationSeconds: 1}},
		{{ID: "a", FilePath: " ", DurationSeconds: 1}},
		{{ID: "a", FilePath: "a.wav", DurationSeconds: 1}, {ID: "a", FilePath: "b.wav", DurationSeconds: 1}},
	}
	for index, input := range badRecordings {
		if _, err := Plan(input, availableWorkers(1), RoundRobin); err == nil {
			t.Errorf("bad recordings case %d was accepted", index)
		}
	}
	badWorkers := [][]model.WorkerState{
		{{ID: 0, Available: true}},
		{{ID: 1, Available: true}, {ID: 1, Available: true}},
		{{ID: 1, Available: true, PendingJobs: 1}},
		{{ID: 1, Available: true, PendingAudioSeconds: 1}},
	}
	for index, workers := range badWorkers {
		if _, err := Plan(recordings(1), workers, RoundRobin); err == nil {
			t.Errorf("bad workers case %d was accepted", index)
		}
	}
	if _, err := Plan(recordings(1), availableWorkers(1), "unknown"); !errors.Is(err, ErrInvalidAlgorithm) {
		t.Fatalf("invalid algorithm: %v", err)
	}
}

func TestEveryRecordingIsAssignedExactlyOnceInInputOrder(t *testing.T) {
	input := recordings(5, 2, 8, 1, 4)
	workers := availableWorkers(3, 1, 2)
	inputCopy := append([]model.Recording(nil), input...)
	workersCopy := append([]model.WorkerState(nil), workers...)
	batch, err := Plan(input, workers, LeastWorkload)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[*ScheduledJob]int)
	for _, queue := range batch.Queues {
		for _, assigned := range queue {
			seen[assigned]++
		}
	}
	for index, assigned := range batch.Jobs {
		if assigned.Recording.ID != input[index].ID || seen[assigned] != 1 {
			t.Fatalf("job %d lost, repeated, or reordered", index)
		}
		if assigned.Job.Status != model.StatusAssigned || assigned.Job.WorkerID <= 0 || assigned.Job.AssignedAt == nil {
			t.Fatalf("job %d lacks assignment data: %+v", index, assigned.Job)
		}
	}
	if len(seen) != len(input) {
		t.Fatalf("got %d assigned jobs, want %d", len(seen), len(input))
	}
	if !reflect.DeepEqual(input, inputCopy) || !reflect.DeepEqual(workers, workersCopy) {
		t.Fatal("Plan modified its inputs")
	}
	for _, state := range batch.Workers {
		if state.PendingJobs != len(batch.Queues[state.ID]) {
			t.Fatalf("worker %d pending count is inconsistent", state.ID)
		}
	}
}

func TestRandomBatchesRespectSelectionRulesAndConserveWork(t *testing.T) {
	random := rand.New(rand.NewSource(20261229))
	for trial := 0; trial < 120; trial++ {
		workerCount := 1 + random.Intn(4)
		durations := make([]float64, random.Intn(24))
		for i := range durations {
			durations[i] = float64(1 + random.Intn(90))
		}
		workers := make([]model.WorkerState, workerCount)
		ids := make([]int, workerCount)
		for i := range workers {
			ids[i] = (i + 1) * 3
			workers[i] = model.WorkerState{ID: ids[i], Available: true}
		}
		random.Shuffle(len(workers), func(i, j int) { workers[i], workers[j] = workers[j], workers[i] })
		for _, algorithm := range []Algorithm{RoundRobin, LeastQueue, LeastWorkload} {
			batch, err := Plan(recordings(durations...), workers, algorithm)
			if err != nil {
				t.Fatalf("trial %d algorithm %s: %v", trial, algorithm, err)
			}
			counts := make(map[int]int)
			assignedAudio := make(map[int]float64)
			seen := make(map[*ScheduledJob]bool)
			for index, assigned := range batch.Jobs {
				if assigned.Recording.ID != recordings(durations...)[index].ID || seen[assigned] {
					t.Fatalf("trial %d: reordered or duplicated job %d", trial, index)
				}
				seen[assigned] = true
				wantID := ids[index%workerCount]
				if algorithm != RoundRobin {
					wantID = ids[0]
					for _, id := range ids[1:] {
						if algorithm == LeastQueue && counts[id] < counts[wantID] || algorithm == LeastWorkload && assignedAudio[id] < assignedAudio[wantID] {
							wantID = id
						}
					}
				}
				if assigned.Job.WorkerID != wantID {
					t.Fatalf("trial %d algorithm %s job %d: got worker %d, want %d", trial, algorithm, index, assigned.Job.WorkerID, wantID)
				}
				counts[wantID]++
				assignedAudio[wantID] += durations[index]
			}
			for _, state := range batch.Workers {
				if state.PendingJobs != counts[state.ID] || state.PendingAudioSeconds != assignedAudio[state.ID] {
					t.Fatalf("trial %d algorithm %s worker %d: counters disagree with assignments", trial, algorithm, state.ID)
				}
				if len(batch.Queues[state.ID]) != counts[state.ID] {
					t.Fatalf("trial %d algorithm %s worker %d: queue length mismatch", trial, algorithm, state.ID)
				}
			}
		}
	}
}
