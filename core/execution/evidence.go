package execution

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// FileRecorder appends hash-chained JSONL evidence records. It is intended for
// one writer process per file; Append is safe for concurrent goroutines.
type FileRecorder struct {
	mu   sync.Mutex
	file *os.File
	path string
	prev string
}

// NewFileRecorder opens (or creates) an evidence file, restoring the previous
// hash from its last complete record so a restart does not break the chain.
func NewFileRecorder(path string) (*FileRecorder, error) {
	if path == "" {
		return nil, errors.New("evidence path is required")
	}
	path = filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("evidence directory: %w", err)
	}
	prev, err := lastEvidenceHash(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open evidence file: %w", err)
	}
	return &FileRecorder{file: f, path: path, prev: prev}, nil
}

// Append implements Recorder.
func (r *FileRecorder) Append(_ context.Context, event Event) error {
	if r == nil || r.file == nil {
		return errors.New("evidence recorder is closed")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if event.Time.IsZero() {
		event.Time = time.Now().UTC()
	}
	if event.ID == "" {
		event.ID = randomID()
	}
	event.PrevHash = r.prev
	event.Hash = ""
	base, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal evidence event: %w", err)
	}
	sum := sha256.Sum256(base)
	event.Hash = hex.EncodeToString(sum[:])
	line, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal chained evidence event: %w", err)
	}
	line = append(line, '\n')
	if _, err := r.file.Write(line); err != nil {
		return fmt.Errorf("append evidence event: %w", err)
	}
	if err := r.file.Sync(); err != nil {
		return fmt.Errorf("sync evidence file: %w", err)
	}
	r.prev = event.Hash
	return nil
}

func (r *FileRecorder) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

func (r *FileRecorder) Close() error {
	if r == nil || r.file == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.file.Close()
	r.file = nil
	return err
}

func lastEvidenceHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("read evidence file: %w", err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	last := ""
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var event Event
		if err := json.Unmarshal(line, &event); err != nil {
			return "", fmt.Errorf("evidence file contains an invalid record: %w", err)
		}
		last = event.Hash
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("scan evidence file: %w", err)
	}
	return last, nil
}

// VerifyEvidence checks the hash chain and returns the number of records.
func VerifyEvidence(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	prev := ""
	count := 0
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var event Event
		if err := json.Unmarshal(line, &event); err != nil {
			return count, fmt.Errorf("record %d: %w", count+1, err)
		}
		if event.PrevHash != prev {
			return count, fmt.Errorf("record %d: previous hash mismatch", count+1)
		}
		stored := event.Hash
		event.Hash = ""
		base, err := json.Marshal(event)
		if err != nil {
			return count, fmt.Errorf("record %d: %w", count+1, err)
		}
		sum := sha256.Sum256(base)
		if hex.EncodeToString(sum[:]) != stored {
			return count, fmt.Errorf("record %d: hash mismatch", count+1)
		}
		prev = stored
		count++
	}
	if err := scanner.Err(); err != nil {
		return count, err
	}
	return count, nil
}
