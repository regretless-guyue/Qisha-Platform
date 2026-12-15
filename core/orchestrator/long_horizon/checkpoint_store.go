package longhorizon

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Checkpoint is an immutable snapshot of a Controller at a point in time.
type Checkpoint struct {
	ID         string             `json:"id"`
	Label      string             `json:"label,omitempty"`
	CreatedAt  time.Time          `json:"created_at"`
	Snapshot   ControllerSnapshot `json:"snapshot"`
	RolledBack string             `json:"rolled_back,omitempty"`
}

// CheckpointStore persists checkpoints. Implementations must treat IDs as
// opaque strings and return List results ordered from oldest to newest.
type CheckpointStore interface {
	Save(cp Checkpoint) error
	List() ([]Checkpoint, error)
	Delete(id string) error
}

// MemoryCheckpointStore keeps checkpoints in memory only.
type MemoryCheckpointStore struct {
	items []Checkpoint
}

// NewMemoryCheckpointStore returns an empty in-memory store.
func NewMemoryCheckpointStore() *MemoryCheckpointStore {
	return &MemoryCheckpointStore{}
}

// Save appends or replaces a checkpoint.
func (s *MemoryCheckpointStore) Save(cp Checkpoint) error {
	if s == nil {
		return errors.New("longhorizon: nil checkpoint store")
	}
	for i := range s.items {
		if s.items[i].ID == cp.ID {
			s.items[i] = cloneCheckpoint(cp)
			return nil
		}
	}
	s.items = append(s.items, cloneCheckpoint(cp))
	return nil
}

// List returns copies of all checkpoints in insertion order.
func (s *MemoryCheckpointStore) List() ([]Checkpoint, error) {
	if s == nil {
		return nil, nil
	}
	out := make([]Checkpoint, len(s.items))
	for i := range s.items {
		out[i] = cloneCheckpoint(s.items[i])
	}
	return out, nil
}

// Delete removes a checkpoint by ID. Unknown IDs are ignored.
func (s *MemoryCheckpointStore) Delete(id string) error {
	if s == nil {
		return nil
	}
	for i := range s.items {
		if s.items[i].ID == id {
			s.items = append(s.items[:i], s.items[i+1:]...)
			return nil
		}
	}
	return nil
}

// FileCheckpointStore persists checkpoints as one JSON file per checkpoint in
// a directory. Writes are atomic (temporary file followed by rename).
type FileCheckpointStore struct {
	dir string
}

// NewFileCheckpointStore creates dir if needed and returns a file-backed store.
func NewFileCheckpointStore(dir string) (*FileCheckpointStore, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("longhorizon: checkpoint directory is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("longhorizon: create checkpoint directory: %w", err)
	}
	return &FileCheckpointStore{dir: dir}, nil
}

// Save writes the checkpoint atomically as <id>.json.
func (s *FileCheckpointStore) Save(cp Checkpoint) error {
	if s == nil {
		return errors.New("longhorizon: nil checkpoint store")
	}
	if err := validateCheckpointID(cp.ID); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return fmt.Errorf("longhorizon: marshal checkpoint: %w", err)
	}
	path := filepath.Join(s.dir, cp.ID+".json")
	tmp, err := os.CreateTemp(s.dir, cp.ID+".*.tmp")
	if err != nil {
		return fmt.Errorf("longhorizon: create checkpoint temp file: %w", err)
	}
	tmpPath := tmp.Name()
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("longhorizon: write checkpoint: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("longhorizon: sync checkpoint: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("longhorizon: close checkpoint: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("longhorizon: replace checkpoint: %w", err)
	}
	removeTemp = false
	return nil
}

// List reads every checkpoint JSON file in lexical ID order.
func (s *FileCheckpointStore) List() ([]Checkpoint, error) {
	if s == nil {
		return nil, nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("longhorizon: list checkpoints: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	out := make([]Checkpoint, 0, len(names))
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			return nil, fmt.Errorf("longhorizon: read checkpoint %s: %w", name, err)
		}
		var cp Checkpoint
		if err := json.Unmarshal(data, &cp); err != nil {
			return nil, fmt.Errorf("longhorizon: decode checkpoint %s: %w", name, err)
		}
		out = append(out, cp)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

// Delete removes the checkpoint file for id. Missing files are ignored.
func (s *FileCheckpointStore) Delete(id string) error {
	if err := validateCheckpointID(id); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(s.dir, id+".json"))
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("longhorizon: delete checkpoint %s: %w", id, err)
	}
	return nil
}

func validateCheckpointID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return fmt.Errorf("longhorizon: invalid checkpoint id %q", id)
	}
	return nil
}

// cloneCheckpoint deep-copies a checkpoint's mutable parts.
func cloneCheckpoint(cp Checkpoint) Checkpoint {
	out := cp
	out.Snapshot = cloneControllerSnapshot(cp.Snapshot)
	return out
}
