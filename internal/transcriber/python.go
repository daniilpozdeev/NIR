package transcriber

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"nir/internal/model"
)

type PythonConfig struct {
	Python          string
	Script          string
	Model           string
	CPUThreads      int
	ComputeType     string
	Language        string
	BeamSize        int
	ModelCache      string
	Offline         bool
	StartupTimeout  time.Duration
	JobTimeout      time.Duration
	ShutdownTimeout time.Duration
}

type protocolMessage struct {
	Type      string `json:"type"`
	JobID     string `json:"job_id,omitempty"`
	AudioPath string `json:"audio_path,omitempty"`
	Text      string `json:"text,omitempty"`
	Language  string `json:"language,omitempty"`
	Error     string `json:"error,omitempty"`
}

type pythonTranscriber struct {
	cmd             *exec.Cmd
	stdin           io.WriteCloser
	stdout          *bufio.Scanner
	jobTimeout      time.Duration
	shutdownTimeout time.Duration
	stopped         bool
}

// NewPythonFactory starts a separate long-lived Python process per Go worker.
func NewPythonFactory(config PythonConfig) (Factory, error) {
	if strings.TrimSpace(config.Python) == "" || strings.TrimSpace(config.Script) == "" {
		return nil, fmt.Errorf("python executable and worker script are required")
	}
	if config.Model == "" {
		config.Model = "tiny"
	}
	if config.CPUThreads < 1 {
		return nil, fmt.Errorf("CPUThreads must be positive")
	}
	if config.ComputeType == "" {
		config.ComputeType = "int8"
	}
	if config.ComputeType != "int8" && config.ComputeType != "float32" {
		return nil, fmt.Errorf("unsupported compute type: %q", config.ComputeType)
	}
	if config.Language == "" {
		config.Language = "ru"
	}
	if config.BeamSize < 1 {
		return nil, fmt.Errorf("BeamSize must be positive")
	}
	if config.ModelCache == "" {
		config.ModelCache = ".models"
	}
	if config.StartupTimeout <= 0 {
		config.StartupTimeout = 2 * time.Minute
	}
	if config.JobTimeout <= 0 {
		config.JobTimeout = 15 * time.Minute
	}
	if config.ShutdownTimeout <= 0 {
		config.ShutdownTimeout = 5 * time.Second
	}
	return func(ctx context.Context, _ int) (Transcriber, error) {
		return startPython(ctx, config)
	}, nil
}

func startPython(ctx context.Context, config PythonConfig) (*pythonTranscriber, error) {
	args := []string{
		config.Script,
		"--model", config.Model,
		"--cpu-threads", strconv.Itoa(config.CPUThreads),
		"--compute-type", config.ComputeType,
		"--language", config.Language,
		"--beam-size", strconv.Itoa(config.BeamSize),
		"--model-cache", config.ModelCache,
	}
	if config.Offline {
		args = append(args, "--offline")
	}
	cmd := exec.Command(config.Python, args...)
	// JSON Lines is UTF-8 on every platform, including Windows consoles.
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8")
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, err
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	process := &pythonTranscriber{
		cmd:             cmd,
		stdin:           stdin,
		stdout:          scanner,
		jobTimeout:      config.JobTimeout,
		shutdownTimeout: config.ShutdownTimeout,
	}
	readyCtx, cancel := context.WithTimeout(ctx, config.StartupTimeout)
	defer cancel()
	message, err := process.readMessage(readyCtx)
	if err != nil {
		return nil, fmt.Errorf("python READY handshake: %w", err)
	}
	if message.Type != "ready" {
		process.terminate()
		return nil, fmt.Errorf("python READY handshake: unexpected message %q", message.Type)
	}
	return process, nil
}

func (p *pythonTranscriber) Transcribe(ctx context.Context, jobID string, recording model.Recording) (Result, error) {
	if p.stopped {
		return Result{}, fmt.Errorf("python process is unavailable")
	}
	jobCtx, cancel := context.WithTimeout(ctx, p.jobTimeout)
	defer cancel()
	if err := jobCtx.Err(); err != nil {
		return Result{}, err
	}
	request := protocolMessage{Type: "transcribe", JobID: jobID, AudioPath: recording.FilePath}
	if err := json.NewEncoder(p.stdin).Encode(request); err != nil {
		p.terminate()
		return Result{}, fmt.Errorf("send Python request: %w", err)
	}
	message, err := p.readMessage(jobCtx)
	if err != nil {
		return Result{}, fmt.Errorf("read Python result: %w", err)
	}
	if message.Type != "result" || message.JobID != jobID {
		p.terminate()
		return Result{}, fmt.Errorf("Python result does not match job %q", jobID)
	}
	if message.Error != "" {
		return Result{}, fmt.Errorf("Python ASR: %s", message.Error)
	}
	return Result{Text: message.Text, Language: message.Language, Mode: "asr"}, nil
}

func (p *pythonTranscriber) readMessage(ctx context.Context) (protocolMessage, error) {
	type readResult struct {
		data []byte
		err  error
	}
	read := make(chan readResult, 1)
	go func() {
		if !p.stdout.Scan() {
			err := p.stdout.Err()
			if err == nil {
				err = io.EOF
			}
			read <- readResult{err: err}
			return
		}
		read <- readResult{data: append([]byte(nil), p.stdout.Bytes()...)}
	}()
	select {
	case <-ctx.Done():
		p.terminate()
		<-read
		return protocolMessage{}, ctx.Err()
	case result := <-read:
		if result.err != nil {
			p.terminate()
			return protocolMessage{}, result.err
		}
		var message protocolMessage
		if err := json.Unmarshal(result.data, &message); err != nil {
			p.terminate()
			return protocolMessage{}, fmt.Errorf("invalid Python JSON: %w", err)
		}
		return message, nil
	}
}

func (p *pythonTranscriber) Close() error {
	if p.stopped {
		return nil
	}
	_ = json.NewEncoder(p.stdin).Encode(protocolMessage{Type: "shutdown"})
	_ = p.stdin.Close()
	finished := make(chan error, 1)
	go func() { finished <- p.cmd.Wait() }()
	timer := time.NewTimer(p.shutdownTimeout)
	defer timer.Stop()
	select {
	case err := <-finished:
		p.stopped = true
		return err
	case <-timer.C:
		_ = p.cmd.Process.Kill()
		err := <-finished
		p.stopped = true
		return fmt.Errorf("Python shutdown timed out: %w", err)
	}
}

func (p *pythonTranscriber) terminate() {
	if p.stopped {
		return
	}
	p.stopped = true
	_ = p.stdin.Close()
	_ = p.cmd.Process.Kill()
	_ = p.cmd.Wait()
}
