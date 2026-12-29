package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"nir/internal/manifest"
	"nir/internal/metrics"
	"nir/internal/model"
	"nir/internal/scheduler"
	"nir/internal/transcriber"
	"nir/internal/worker"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка:", err)
		os.Exit(1)
	}
}

func run() error {
	mode := flag.String("mode", "mock", "mock или asr")
	workers := flag.Int("workers", 1, "число обработчиков (1–3)")
	algorithm := flag.String("algorithm", "rr", "rr, least-queue или least-workload")
	manifestPath := flag.String("manifest", "", "CSV с recording_id,file_path,duration_s")
	output := flag.String("output", "results", "корневой каталог результатов")
	modelName := flag.String("model", "tiny", "имя или локальный путь к модели")
	cpuThreads := flag.Int("cpu-threads", 1, "CPU-потоков на ASR Worker")
	python := flag.String("python", defaultPython(), "исполняемый Python")
	modelCache := flag.String("model-cache", ".models", "кэш моделей")
	language := flag.String("language", "ru", "язык ASR")
	computeType := flag.String("compute-type", "int8", "int8 или float32")
	beamSize := flag.Int("beam-size", 1, "beam size")
	mockScale := flag.Float64("mock-scale", 0.01, "секунд ожидания на секунду аудио")
	scenario := flag.String("scenario", "manual", "метка сценария")
	repeat := flag.Int("repeat", 1, "номер повтора")
	ffprobe := flag.String("ffprobe", "ffprobe", "путь к ffprobe для не-WAV")
	offline := flag.Bool("offline", false, "только локальная ASR-модель")
	if err := flag.CommandLine.Parse(os.Args[1:]); err != nil {
		return err
	}
	if flag.NArg() != 0 {
		return fmt.Errorf("неожиданные позиционные аргументы: %v", flag.Args())
	}
	if *mode != "mock" && *mode != "asr" {
		return fmt.Errorf("mode должен быть mock или asr")
	}
	if *workers < 1 || *workers > 3 {
		return fmt.Errorf("workers должен быть от 1 до 3")
	}
	if *algorithm != string(scheduler.RoundRobin) && *algorithm != string(scheduler.LeastQueue) && *algorithm != string(scheduler.LeastWorkload) {
		return fmt.Errorf("неверный algorithm")
	}
	if strings.TrimSpace(*manifestPath) == "" || strings.TrimSpace(*output) == "" {
		return fmt.Errorf("manifest и output обязательны")
	}
	if *cpuThreads < 1 || *beamSize < 1 || *repeat < 1 || *mockScale < 0 {
		return fmt.Errorf("cpu-threads, beam-size, repeat должны быть положительными; mock-scale неотрицателен")
	}
	if strings.TrimSpace(*scenario) == "" {
		return fmt.Errorf("scenario не может быть пустым")
	}
	if *mode == "asr" && (*computeType != "int8" && *computeType != "float32") {
		return fmt.Errorf("compute-type должен быть int8 или float32")
	}
	if *mode == "asr" && *workers**cpuThreads > runtime.NumCPU() {
		return fmt.Errorf("%d workers × %d cpu-threads превышают %d логических CPU", *workers, *cpuThreads, runtime.NumCPU())
	}
	recordings, err := manifest.Read(*manifestPath, *ffprobe)
	if err != nil {
		return err
	}
	if len(recordings) == 0 {
		return fmt.Errorf("manifest пуст")
	}
	manifestAbs, err := filepath.Abs(*manifestPath)
	if err != nil {
		return err
	}
	outputAbs, err := filepath.Abs(*output)
	if err != nil {
		return err
	}
	var token [4]byte
	if _, err := rand.Read(token[:]); err != nil {
		return err
	}
	runID := time.Now().UTC().Format("20060102T150405.000000000Z") + "-" + hex.EncodeToString(token[:])
	runDir := filepath.Join(outputAbs, runID)
	if err := os.MkdirAll(outputAbs, 0755); err != nil {
		return err
	}
	if err := os.Mkdir(runDir, 0755); err != nil {
		return err
	}
	meta := metrics.Meta{RunID: runID, Mode: *mode, Scenario: *scenario, Repeat: *repeat, Algorithm: *algorithm, Workers: *workers, Manifest: manifestAbs, Model: *modelName, CPUThreads: *cpuThreads, ComputeType: *computeType, BeamSize: *beamSize, Language: *language, MockScale: *mockScale, Offline: *offline}
	meta.CPU, meta.RAMBytes, meta.OSVersion = metrics.HostInfo()
	states := make([]model.WorkerState, *workers)
	for i := range states {
		states[i] = model.WorkerState{ID: i + 1, Available: true}
	}
	ctx := context.Background()
	var factory transcriber.Factory
	if *mode == "mock" {
		factory, err = transcriber.NewMockFactory(time.Duration(*mockScale * float64(time.Second)))
		if err != nil {
			return err
		}
	} else {
		if strings.TrimSpace(*modelName) == "" || strings.TrimSpace(*python) == "" || strings.TrimSpace(*language) == "" {
			return fmt.Errorf("model, python и language обязательны для ASR")
		}
		config := transcriber.PythonConfig{Python: *python, Script: filepath.Join("asr", "worker.py"), Model: *modelName, CPUThreads: *cpuThreads, ComputeType: *computeType, Language: *language, BeamSize: *beamSize, ModelCache: *modelCache, Offline: *offline}
		base, err := transcriber.NewPythonFactory(config)
		if err != nil {
			return err
		}
		meta.PythonVersion, meta.FasterWhisperVersion, meta.PyAVVersion = pythonVersions(*python)
		instances := make(map[int]transcriber.Transcriber, *workers)
		defer func() {
			for _, instance := range instances {
				_ = instance.Close()
			}
		}()
		// One identical valid recording warms every process, outside the measured interval.
		warm := recordings[0]
		for _, rec := range recordings {
			if rec.DurationSeconds < warm.DurationSeconds {
				warm = rec
			}
		}
		for _, state := range states {
			instance, err := base(ctx, state.ID)
			if err != nil {
				return fmt.Errorf("ASR worker %d startup: %w", state.ID, err)
			}
			instances[state.ID] = instance
			if _, err := instance.Transcribe(ctx, "warmup-"+strconv.Itoa(state.ID), warm); err != nil {
				return fmt.Errorf("ASR worker %d warmup: %w", state.ID, err)
			}
		}
		factory = func(_ context.Context, id int) (transcriber.Transcriber, error) {
			instance := instances[id]
			if instance == nil {
				return nil, fmt.Errorf("ASR worker %d was not started", id)
			}
			return instance, nil
		}
	}
	planStart := time.Now()
	batch, err := scheduler.Plan(recordings, states, scheduler.Algorithm(*algorithm))
	if err != nil {
		return err
	}
	meta.PlanningS = time.Since(planStart).Seconds()
	started := time.Now()
	runErr := worker.RunBatch(ctx, batch, factory, runDir)
	finished := time.Now()
	meta, rows := metrics.Build(batch, meta, started, finished)
	if err := metrics.Write(runDir, meta, rows); err != nil {
		return errors.Join(runErr, err)
	}
	fmt.Printf("run_id=%s mode=%s scenario=%s repeat=%d algorithm=%s workers=%d completed=%d failed=%d makespan_s=%.3f\nresults=%s\n", runID, *mode, *scenario, *repeat, *algorithm, *workers, meta.CompletedJobs, meta.FailedJobs, meta.MakespanS, runDir)
	return runErr
}

func defaultPython() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(".venv", "Scripts", "python.exe")
	}
	return filepath.Join(".venv", "bin", "python")
}

func pythonVersions(python string) (string, string, string) {
	code := "import sys,importlib.metadata as m; print(sys.version.split()[0]); print(m.version('faster-whisper')); print(m.version('av'))"
	output, err := exec.Command(python, "-c", code).Output()
	if err != nil {
		return "", "", ""
	}
	parts := strings.Fields(string(output))
	if len(parts) != 3 {
		return "", "", ""
	}
	return parts[0], parts[1], parts[2]
}
