package transcriber

import (
	"context"

	"nir/internal/model"
)

// Result contains text from one whole recording.
type Result struct {
	Text     string
	Language string
	Mode     string
}

// Transcriber is owned by one Go worker and used sequentially for its queue.
type Transcriber interface {
	Transcribe(ctx context.Context, jobID string, recording model.Recording) (Result, error)
	Close() error
}

// Factory starts one transcriber for each worker with a nonempty queue.
type Factory func(ctx context.Context, workerID int) (Transcriber, error)
