package main

import (
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"

	"nir/internal/metrics"
)

func runWithArgs(t *testing.T, args ...string) error {
	t.Helper()
	oldArgs, oldFlags := os.Args, flag.CommandLine
	defer func() { os.Args, flag.CommandLine = oldArgs, oldFlags }()
	os.Args = append([]string{"nir"}, args...)
	flag.CommandLine = flag.NewFlagSet("nir", flag.ContinueOnError)
	flag.CommandLine.SetOutput(io.Discard)
	return run()
}

func testManifest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	data := make([]byte, 44+32000)
	copy(data[:4], "RIFF")
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
	copy(data[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:20], 16)
	binary.LittleEndian.PutUint16(data[20:22], 1)
	binary.LittleEndian.PutUint16(data[22:24], 1)
	binary.LittleEndian.PutUint32(data[24:28], 16000)
	binary.LittleEndian.PutUint32(data[28:32], 32000)
	binary.LittleEndian.PutUint16(data[32:34], 2)
	binary.LittleEndian.PutUint16(data[34:36], 16)
	copy(data[36:40], "data")
	binary.LittleEndian.PutUint32(data[40:44], 32000)
	if err := os.WriteFile(filepath.Join(dir, "speech.wav"), data, 0644); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "manifest.csv")
	if err := os.WriteFile(manifest, []byte("recording_id,file_path,duration_s\na,speech.wav,1\nb,speech.wav,1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return manifest
}

func TestCLIProducesTwoIndependentRunsWithParseableArtifacts(t *testing.T) {
	manifest := testManifest(t)
	output := filepath.Join(t.TempDir(), "runs")
	for i := 0; i < 2; i++ {
		if err := runWithArgs(t, "-mode", "mock", "-workers", "2", "-algorithm", "least-workload", "-manifest", manifest, "-output", output, "-scenario", "B", "-repeat", "2", "-mock-scale", "0.001"); err != nil {
			t.Fatal(err)
		}
	}
	folders, err := os.ReadDir(output)
	if err != nil || len(folders) != 2 || folders[0].Name() == folders[1].Name() {
		t.Fatalf("run isolation failed: %v, %v", folders, err)
	}
	for _, folder := range folders {
		path := filepath.Join(output, folder.Name())
		metaJSON, err := os.ReadFile(filepath.Join(path, "meta.json"))
		if err != nil {
			t.Fatal(err)
		}
		var meta metrics.Meta
		if err := json.Unmarshal(metaJSON, &meta); err != nil {
			t.Fatal(err)
		}
		if meta.RunID != folder.Name() || meta.Mode != "mock" || meta.Scenario != "B" || meta.Repeat != 2 || meta.Workers != 2 || meta.CompletedJobs != 2 || meta.FailedJobs != 0 || meta.MakespanS <= 0 {
			t.Fatalf("bad run metadata: %+v", meta)
		}
		csvFile, err := os.Open(filepath.Join(path, "metrics.csv"))
		if err != nil {
			t.Fatal(err)
		}
		records, readErr := csv.NewReader(csvFile).ReadAll()
		closeErr := csvFile.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("CSV read/close: %v, %v", readErr, closeErr)
		}
		if len(records) != 3 || records[1][6] != "job-000001" || records[2][6] != "job-000002" || records[1][9] != "1" || records[2][9] != "2" || records[1][16] != "COMPLETED" || records[2][16] != "COMPLETED" {
			t.Fatalf("bad job metrics: %v", records)
		}
		for _, id := range []string{"job-000001", "job-000002"} {
			if _, err := os.Stat(filepath.Join(path, id, "result.json")); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(path, id, "transcript.txt")); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestCLIRejectsBadArgumentsBeforeCreatingRun(t *testing.T) {
	manifest := testManifest(t)
	cases := []struct {
		name string
		args []string
	}{
		{"bad worker count", []string{"-workers", "0"}},
		{"bad algorithm", []string{"-algorithm", "unknown"}},
		{"bad mode", []string{"-mode", "unknown"}},
		{"bad numeric flag", []string{"-workers", "oops"}},
		{"negative mock scale", []string{"-mock-scale", "-1"}},
		{"unexpected positional argument", []string{"extra"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "must-not-exist")
			args := append([]string{"-manifest", manifest, "-output", output}, test.args...)
			if err := runWithArgs(t, args...); err == nil {
				t.Fatal("invalid CLI arguments were accepted")
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("invalid run created output: %v", err)
			}
		})
	}
}
