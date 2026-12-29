package metrics

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"nir/internal/model"
	"nir/internal/scheduler"
)

type Row struct {
	RunID       string          `json:"run_id"`
	Mode        string          `json:"mode"`
	Scenario    string          `json:"scenario"`
	Repeat      int             `json:"repeat"`
	Algorithm   string          `json:"algorithm"`
	Workers     int             `json:"workers"`
	JobID       string          `json:"job_id"`
	Filename    string          `json:"filename"`
	DurationS   float64         `json:"duration_s"`
	WorkerID    int             `json:"worker_id"`
	AssignedAt  time.Time       `json:"assigned_at"`
	StartedAt   time.Time       `json:"started_at"`
	FinishedAt  time.Time       `json:"finished_at"`
	WaitingS    float64         `json:"waiting_s"`
	ProcessingS float64         `json:"processing_s"`
	TurnaroundS float64         `json:"turnaround_s"`
	Status      model.JobStatus `json:"status"`
	Error       string          `json:"error"`
}

type WorkerLoad struct {
	ID             int     `json:"id"`
	Jobs           int     `json:"jobs"`
	AssignedAudioS float64 `json:"assigned_audio_s"`
	BusyS          float64 `json:"busy_s"`
}

type Meta struct {
	RunID                string       `json:"run_id"`
	Mode                 string       `json:"mode"`
	Scenario             string       `json:"scenario"`
	Repeat               int          `json:"repeat"`
	Algorithm            string       `json:"algorithm"`
	Workers              int          `json:"workers"`
	Manifest             string       `json:"manifest"`
	Model                string       `json:"model,omitempty"`
	CPUThreads           int          `json:"cpu_threads"`
	ComputeType          string       `json:"compute_type,omitempty"`
	BeamSize             int          `json:"beam_size,omitempty"`
	Language             string       `json:"language,omitempty"`
	MockScale            float64      `json:"mock_scale,omitempty"`
	Offline              bool         `json:"offline,omitempty"`
	OS                   string       `json:"os"`
	OSVersion            string       `json:"os_version,omitempty"`
	Arch                 string       `json:"arch"`
	CPU                  string       `json:"cpu"`
	LogicalCPUs          int          `json:"logical_cpus"`
	RAMBytes             uint64       `json:"ram_bytes,omitempty"`
	GoVersion            string       `json:"go_version"`
	PythonVersion        string       `json:"python_version,omitempty"`
	FasterWhisperVersion string       `json:"faster_whisper_version,omitempty"`
	PyAVVersion          string       `json:"pyav_version,omitempty"`
	StartedAt            time.Time    `json:"started_at"`
	FinishedAt           time.Time    `json:"finished_at"`
	PlanningS            float64      `json:"planning_s"`
	MakespanS            float64      `json:"makespan_s"`
	TotalJobs            int          `json:"total_jobs"`
	CompletedJobs        int          `json:"completed_jobs"`
	FailedJobs           int          `json:"failed_jobs"`
	WorkerLoads          []WorkerLoad `json:"worker_loads"`
}

var header = []string{"run_id", "mode", "scenario", "repeat", "algorithm", "workers", "job_id", "filename", "duration_s", "worker_id", "assigned_at", "started_at", "finished_at", "waiting_s", "processing_s", "turnaround_s", "status", "error"}

// Build uses time.Time.Sub, which uses Go's monotonic clock when present.
func Build(batch *scheduler.Batch, meta Meta, executionStart, executionEnd time.Time) (Meta, []Row) {
	meta.OS, meta.Arch, meta.GoVersion, meta.LogicalCPUs = runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.NumCPU()
	meta.StartedAt, meta.FinishedAt = executionStart, executionEnd
	meta.MakespanS = 0
	meta.TotalJobs = len(batch.Jobs)
	loads := make(map[int]*WorkerLoad)
	meta.WorkerLoads = make([]WorkerLoad, len(batch.Workers))
	for index, state := range batch.Workers {
		meta.WorkerLoads[index] = WorkerLoad{ID: state.ID}
		loads[state.ID] = &meta.WorkerLoads[index]
	}
	rows := make([]Row, 0, len(batch.Jobs))
	for _, assigned := range batch.Jobs {
		job := assigned.Job
		row := Row{RunID: meta.RunID, Mode: meta.Mode, Scenario: meta.Scenario, Repeat: meta.Repeat, Algorithm: meta.Algorithm, Workers: meta.Workers, JobID: job.ID, Filename: filepath.Base(assigned.Recording.FilePath), DurationS: assigned.Recording.DurationSeconds, WorkerID: job.WorkerID, Status: job.Status, Error: job.Error}
		if job.AssignedAt != nil {
			row.AssignedAt = *job.AssignedAt
		}
		if job.StartedAt != nil {
			row.StartedAt = *job.StartedAt
			row.WaitingS = job.StartedAt.Sub(batch.AvailableAt).Seconds()
		}
		if job.FinishedAt != nil {
			row.FinishedAt = *job.FinishedAt
			row.TurnaroundS = job.FinishedAt.Sub(batch.AvailableAt).Seconds()
			if elapsed := job.FinishedAt.Sub(executionStart).Seconds(); elapsed > meta.MakespanS {
				meta.MakespanS = elapsed
			}
			if job.StartedAt != nil {
				row.ProcessingS = job.FinishedAt.Sub(*job.StartedAt).Seconds()
			}
		}
		if job.Status == model.StatusCompleted {
			meta.CompletedJobs++
		} else if job.Status == model.StatusFailed {
			meta.FailedJobs++
		}
		if load := loads[job.WorkerID]; load != nil {
			load.Jobs++
			load.AssignedAudioS += row.DurationS
			load.BusyS += row.ProcessingS
		}
		rows = append(rows, row)
	}
	return meta, rows
}

func Write(dir string, meta Meta, rows []Row) error {
	file, err := os.OpenFile(filepath.Join(dir, "metrics.csv"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	writer := csv.NewWriter(file)
	_ = writer.Write(header)
	for _, row := range rows {
		stamp := func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.UTC().Format(time.RFC3339Nano)
		}
		value := func(n float64) string { return strconv.FormatFloat(n, 'f', 6, 64) }
		_ = writer.Write([]string{row.RunID, row.Mode, row.Scenario, strconv.Itoa(row.Repeat), row.Algorithm, strconv.Itoa(row.Workers), row.JobID, row.Filename, value(row.DurationS), strconv.Itoa(row.WorkerID), stamp(row.AssignedAt), stamp(row.StartedAt), stamp(row.FinishedAt), value(row.WaitingS), value(row.ProcessingS), value(row.TurnaroundS), string(row.Status), row.Error})
	}
	writer.Flush()
	writeErr := writer.Error()
	if err := file.Close(); err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	if err := writeJSON(filepath.Join(dir, "metrics.json"), rows); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(dir, "meta.json"), meta); err != nil {
		return err
	}
	failures := make([]Row, 0)
	for _, row := range rows {
		if row.Status == model.StatusFailed {
			failures = append(failures, row)
		}
	}
	if err := writeJSON(filepath.Join(dir, "errors.json"), failures); err != nil {
		return err
	}
	return nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
