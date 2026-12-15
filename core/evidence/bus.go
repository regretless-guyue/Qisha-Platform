package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Bus is a lightweight in-process fan-out event bus for evidence records.
// Publishing never blocks on a slow subscriber: the newest records are kept in
// a bounded history ring and subscribers can also read the history on demand.
type Bus struct {
	mu        sync.RWMutex
	subs      map[uint64]chan Record
	nextID    uint64
	history   []Record
	maxHist   int
	closed    bool
	published uint64
}

// NewBus creates a bus with a bounded history. A maxHist <= 0 disables history.
func NewBus(maxHist int) *Bus {
	return &Bus{subs: make(map[uint64]chan Record), maxHist: maxHist}
}

// Subscribe returns a receive-only channel and an unsubscribe function.
// The channel is never closed by the bus; readers should select on it and stop
// after calling the returned function.
func (b *Bus) Subscribe(buffer int) (<-chan Record, func()) {
	if buffer < 0 {
		buffer = 0
	}
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	ch := make(chan Record, buffer)
	b.subs[id] = ch
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, id)
			b.mu.Unlock()
		})
	}
}

// Publish makes a defensive copy of the record, appends it to history, and
// attempts a non-blocking send to each subscriber. It returns the number of
// subscribers that accepted the record immediately.
func (b *Bus) Publish(ctx context.Context, record Record) int {
	if b == nil {
		return 0
	}
	if ctx != nil {
		select {
		case <-ctx.Done():
			return 0
		default:
		}
	}
	record = record.Normalize(false)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return 0
	}
	b.published++
	if b.maxHist > 0 {
		if len(b.history) >= b.maxHist {
			copy(b.history, b.history[1:])
			b.history[len(b.history)-1] = record
		} else {
			b.history = append(b.history, record)
		}
	}
	channels := make([]chan Record, 0, len(b.subs))
	for _, ch := range b.subs {
		channels = append(channels, ch)
	}
	b.mu.Unlock()
	delivered := 0
	for _, ch := range channels {
		select {
		case ch <- record:
			delivered++
		default:
		}
	}
	return delivered
}

// History returns a copy of the bounded history.
func (b *Bus) History() []Record {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]Record(nil), b.history...)
}

// Published returns the number of records accepted by the bus.
func (b *Bus) Published() uint64 {
	if b == nil {
		return 0
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.published
}

// Close detaches subscribers and rejects future publishes.
func (b *Bus) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.closed = true
	b.subs = make(map[uint64]chan Record)
	b.mu.Unlock()
}

// JSONLStore appends one evidence record per line. It is safe for concurrent
// use and never stores raw command output.
type JSONLStore struct {
	Path string
	mu   sync.Mutex
}

func (s *JSONLStore) Append(record Record) error {
	if s == nil || s.Path == "" {
		return errors.New("evidence jsonl store: path is required")
	}
	record = record.Normalize(false)
	if err := record.Validate(); err != nil {
		return fmt.Errorf("evidence jsonl store: %w", err)
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if dir := filepath.Dir(s.Path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(s.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
