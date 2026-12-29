package transcriber

import (
	"context"
	"fmt"
	"time"

	"nir/internal/model"
)

type mockTranscriber struct {
	delayPerAudioSecond time.Duration
}

// NewMockFactory makes duration-based work without starting Python.
// A 10 ms scale means a 10 s recording takes about 100 ms of wall time.
func NewMockFactory(delayPerAudioSecond time.Duration) (Factory, error) {
	if delayPerAudioSecond < 0 {
		return nil, fmt.Errorf("mock delay scale must not be negative")
	}
	return func(_ context.Context, _ int) (Transcriber, error) {
		return &mockTranscriber{delayPerAudioSecond: delayPerAudioSecond}, nil
	}, nil
}

func (m *mockTranscriber) Transcribe(ctx context.Context, _ string, recording model.Recording) (Result, error) {
	delay := time.Duration(float64(m.delayPerAudioSecond) * recording.DurationSeconds)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case <-timer.C:
		return Result{Text: "[MOCK] recording " + recording.ID, Mode: "mock"}, nil
	}
}

func (m *mockTranscriber) Close() error { return nil }
