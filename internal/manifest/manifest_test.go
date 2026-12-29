package manifest

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadChecksWAVDurationAndOrder(t *testing.T) {
	dir := t.TempDir()
	writeTestWAV(t, dir, "a.wav")
	manifest := filepath.Join(dir, "test.csv")
	if err := os.WriteFile(manifest, []byte("recording_id,file_path,duration_s\nsecond,a.wav,1\nfirst,a.wav,1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	recordings, err := Read(manifest, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(recordings) != 2 || recordings[0].ID != "second" || recordings[1].ID != "first" || recordings[0].DurationSeconds != 1 {
		t.Fatalf("unexpected recordings: %+v", recordings)
	}
	if err := os.WriteFile(manifest, []byte("recording_id,file_path,duration_s\na,a.wav,2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(manifest, ""); err == nil || !strings.Contains(err.Error(), "duration mismatch") {
		t.Fatalf("expected mismatch, got %v", err)
	}
}

func writeTestWAV(t *testing.T, dir, name string) string {
	t.Helper()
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
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadRejectsInvalidManifestAndAudio(t *testing.T) {
	dir := t.TempDir()
	writeTestWAV(t, dir, "valid.wav")
	if err := os.WriteFile(filepath.Join(dir, "empty.wav"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "input.csv")
	cases := []struct {
		name string
		csv  string
		want string
	}{
		{"missing header", "recording_id,duration_s\na,1\n", "requires recording_id and file_path"},
		{"duplicate ID", "recording_id,file_path\na,valid.wav\na,valid.wav\n", "duplicate recording_id"},
		{"missing file", "recording_id,file_path\na,missing.wav\n", "missing.wav"},
		{"empty audio", "recording_id,file_path\na,empty.wav\n", "empty or not regular"},
		{"zero duration", "recording_id,file_path,duration_s\na,valid.wav,0\n", "invalid duration_s"},
		{"nan duration", "recording_id,file_path,duration_s\na,valid.wav,NaN\n", "invalid duration_s"},
		{"malformed CSV", "recording_id,file_path\na,\"valid.wav\n", "parse error"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(manifest, []byte(test.csv), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := Read(manifest, "")
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("wanted error containing %q, got %v", test.want, err)
			}
		})
	}
}

func TestReadAcceptsBOMAndProbesMissingDuration(t *testing.T) {
	dir := t.TempDir()
	path := writeTestWAV(t, dir, "speech sample.wav")
	manifest := filepath.Join(dir, "input.csv")
	if err := os.WriteFile(manifest, []byte("\xef\xbb\xbfrecording_id,file_path,duration_s\na,speech sample.wav,\n"), 0644); err != nil {
		t.Fatal(err)
	}
	recordings, err := Read(manifest, "")
	if err != nil || len(recordings) != 1 || recordings[0].DurationSeconds != 1 || recordings[0].FilePath != path {
		t.Fatalf("unexpected recording: %+v, %v", recordings, err)
	}
}

func TestProbeDurationRejectsTruncatedWAV(t *testing.T) {
	dir := t.TempDir()
	path := writeTestWAV(t, dir, "cut.wav")
	if err := os.Truncate(path, 45); err != nil {
		t.Fatal(err)
	}
	if _, err := ProbeDuration(path, ""); err == nil || !strings.Contains(err.Error(), "exceeds file size") {
		t.Fatalf("truncated WAV was accepted: %v", err)
	}
}
