package manifest

import (
	"context"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nir/internal/model"
)

// Read keeps CSV order and verifies every supplied duration against the file.
// Paths in the CSV are relative to the manifest location.
func Read(path, ffprobe string) ([]model.Recording, error) {
	manifestPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(manifestPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read manifest header: %w", err)
	}
	columns := make(map[string]int, len(header))
	for index, name := range header {
		if index == 0 {
			name = strings.TrimPrefix(name, "\ufeff")
		}
		columns[strings.ToLower(strings.TrimSpace(name))] = index
	}
	idColumn, hasID := columns["recording_id"]
	pathColumn, hasPath := columns["file_path"]
	durationColumn, hasDuration := columns["duration_s"]
	if !hasID || !hasPath {
		return nil, fmt.Errorf("manifest requires recording_id and file_path columns")
	}

	var recordings []model.Recording
	seen := make(map[string]bool)
	for line := 2; ; line++ {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("manifest line %d: %w", line, err)
		}
		if idColumn >= len(row) || pathColumn >= len(row) || (hasDuration && durationColumn >= len(row)) {
			return nil, fmt.Errorf("manifest line %d has too few columns", line)
		}
		id := strings.TrimSpace(row[idColumn])
		if id == "" || seen[id] {
			return nil, fmt.Errorf("manifest line %d has an empty or duplicate recording_id: %q", line, id)
		}
		seen[id] = true
		relativePath := strings.TrimSpace(row[pathColumn])
		if relativePath == "" {
			return nil, fmt.Errorf("manifest line %d has an empty file_path", line)
		}
		audioPath := relativePath
		if !filepath.IsAbs(audioPath) {
			audioPath = filepath.Join(filepath.Dir(manifestPath), audioPath)
		}
		audioPath, err = filepath.Abs(audioPath)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(audioPath)
		if err != nil {
			return nil, fmt.Errorf("manifest line %d file %q: %w", line, audioPath, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, fmt.Errorf("manifest line %d file %q is empty or not regular", line, audioPath)
		}
		actual, err := ProbeDuration(audioPath, ffprobe)
		if err != nil {
			return nil, fmt.Errorf("manifest line %d file %q: %w", line, audioPath, err)
		}
		if hasDuration && strings.TrimSpace(row[durationColumn]) != "" {
			given, err := strconv.ParseFloat(strings.TrimSpace(row[durationColumn]), 64)
			if err != nil || math.IsNaN(given) || math.IsInf(given, 0) || given <= 0 {
				return nil, fmt.Errorf("manifest line %d has an invalid duration_s", line)
			}
			tolerance := math.Max(0.1, actual*0.01)
			if math.Abs(given-actual) > tolerance {
				return nil, fmt.Errorf("manifest line %d duration mismatch: given %.3f s, file %.3f s", line, given, actual)
			}
		}
		recordings = append(recordings, model.Recording{ID: id, FilePath: audioPath, DurationSeconds: actual})
	}
	return recordings, nil
}

// ProbeDuration reads PCM/float WAV metadata locally; other formats need ffprobe.
func ProbeDuration(path, ffprobe string) (float64, error) {
	if strings.EqualFold(filepath.Ext(path), ".wav") {
		return wavDuration(path)
	}
	if ffprobe == "" {
		ffprobe = "ffprobe"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", path).Output()
	if err != nil {
		return 0, fmt.Errorf("ffprobe required for non-WAV audio: %w", err)
	}
	duration, err := strconv.ParseFloat(strings.TrimSpace(string(output)), 64)
	if err != nil || duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		return 0, fmt.Errorf("ffprobe returned an invalid duration")
	}
	return duration, nil
}

func wavDuration(path string) (float64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}
	var header [12]byte
	if _, err := io.ReadFull(file, header[:]); err != nil {
		return 0, err
	}
	if string(header[:4]) != "RIFF" || string(header[8:]) != "WAVE" {
		return 0, fmt.Errorf("not a RIFF/WAVE file")
	}
	var byteRate, dataBytes int64
	for {
		var chunk [8]byte
		_, err := io.ReadFull(file, chunk[:])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("incomplete WAV chunk header: %w", err)
		}
		size := int64(binary.LittleEndian.Uint32(chunk[4:]))
		position, err := file.Seek(0, io.SeekCurrent)
		if err != nil {
			return 0, err
		}
		padding := size % 2
		if position+size+padding > info.Size() {
			return 0, fmt.Errorf("WAV chunk exceeds file size")
		}
		if string(chunk[:4]) == "fmt " {
			if size < 16 {
				return 0, fmt.Errorf("invalid WAV format chunk")
			}
			var format [16]byte
			if _, err := io.ReadFull(file, format[:]); err != nil {
				return 0, err
			}
			code := binary.LittleEndian.Uint16(format[:2])
			if code != 1 && code != 3 {
				return 0, fmt.Errorf("only PCM or IEEE float WAV is supported")
			}
			byteRate = int64(binary.LittleEndian.Uint32(format[8:12]))
			if byteRate <= 0 {
				return 0, fmt.Errorf("invalid WAV byte rate")
			}
			if _, err := file.Seek(size-16+padding, io.SeekCurrent); err != nil {
				return 0, err
			}
		} else {
			if string(chunk[:4]) == "data" {
				dataBytes += size
			}
			if _, err := file.Seek(size+padding, io.SeekCurrent); err != nil {
				return 0, err
			}
		}
	}
	if byteRate == 0 || dataBytes == 0 {
		return 0, fmt.Errorf("WAV format or audio data is missing")
	}
	return float64(dataBytes) / float64(byteRate), nil
}
