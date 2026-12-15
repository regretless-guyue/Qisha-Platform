package armor

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// UsageSummary is the portable token accounting recorded in evidence.
type UsageSummary struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
}

// EvidenceEvent is one line of the append-only evidence log. A JSONL line is
// linked to the previous line by Hash = SHA-256(prevHash + "\n" + canonical
// event without ID/Hash/MAC). MAC optionally authenticates Hash with HMAC.
type EvidenceEvent struct {
	Seq                 uint64           `json:"seq"`
	ID                  string           `json:"id,omitempty"`
	Time                string           `json:"time"`
	Kind                string           `json:"kind"`
	Role                string           `json:"role,omitempty"`
	TaskID              string           `json:"task_id,omitempty"`
	ProfileID           int64            `json:"profile_id,omitempty"`
	Model               string           `json:"model,omitempty"`
	Format              string           `json:"format,omitempty"`
	OriginalRequestHash string           `json:"original_request_hash,omitempty"`
	RequestHash         string           `json:"request_hash,omitempty"`
	ResponseHash        string           `json:"response_hash,omitempty"`
	ResponseChars       int              `json:"response_chars,omitempty"`
	Transformations     []Transformation `json:"transformations,omitempty"`
	Verdict             *Verdict         `json:"verdict,omitempty"`
	Outcome             string           `json:"outcome,omitempty"`
	Error               string           `json:"error,omitempty"`
	Usage               *UsageSummary    `json:"usage,omitempty"`
	DurationMS          int64            `json:"duration_ms,omitempty"`
	Data                map[string]any   `json:"data,omitempty"`
	PrevHash            string           `json:"prev_hash"`
	Hash                string           `json:"hash"`
	MAC                 string           `json:"mac,omitempty"`
}

// Transformation describes one applied (or skipped) layer step.
type Transformation struct {
	Layer   string `json:"layer"`
	Target  string `json:"target,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Changes int    `json:"changes,omitempty"`
	Status  string `json:"status,omitempty"`
}

// EvidenceLog is a process-wide append-only JSONL writer/reader for one path.
type EvidenceLog struct {
	mu       sync.Mutex
	path     string
	key      []byte
	file     *os.File
	seq      uint64
	prevHash string
}

// OpenEvidenceLog opens (or creates) the log and verifies existing content
// before appending to it. A corrupt chain is reported as an error.
func OpenEvidenceLog(path string, key []byte) (*EvidenceLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	l := &EvidenceLog{path: path, key: key}
	if _, err := os.Stat(path); err == nil {
		res, err := VerifyEvidenceFile(path, key)
		if err != nil {
			return nil, err
		}
		if !res.Valid {
			return nil, fmt.Errorf("armor evidence chain invalid at seq %d: %s", res.BrokenAt, res.Reason)
		}
		l.seq = res.Events
		l.prevHash = res.LastHash
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	l.file = f
	return l, nil
}

// Path returns the log file path.
func (l *EvidenceLog) Path() string { return l.path }

// Verify checks the whole chain while holding the append lock, so a concurrent
// write can never be observed as a partial JSON line.
func (l *EvidenceLog) Verify(key []byte) (VerifyResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return VerifyEvidenceFile(l.path, key)
}

// Tail reads the last n events while holding the append lock.
func (l *EvidenceLog) Tail(n int) ([]EvidenceEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return ReadEvidenceTail(l.path, n)
}

// Append seals and writes one event. Seq/PrevHash/Time are filled when empty.
func (l *EvidenceLog) Append(ev EvidenceEvent) (EvidenceEvent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return ev, fmt.Errorf("evidence log is closed")
	}
	if ev.Seq == 0 {
		ev.Seq = l.seq + 1
	}
	if ev.Seq != l.seq+1 {
		return ev, fmt.Errorf("evidence seq must be %d, got %d", l.seq+1, ev.Seq)
	}
	if ev.Time == "" {
		ev.Time = time.Now().UTC().Format(time.RFC3339Nano)
	}
	ev.PrevHash = l.prevHash
	ev.ID = ""
	ev.Hash = ""
	ev.MAC = ""
	hash, err := eventHash(ev)
	if err != nil {
		return ev, err
	}
	ev.Hash = hash
	ev.ID = hash[:16]
	if len(l.key) > 0 {
		mac := hmac.New(sha256.New, l.key)
		mac.Write([]byte(hash))
		ev.MAC = hex.EncodeToString(mac.Sum(nil))
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return ev, err
	}
	line := append(raw, '\n')
	if _, err := l.file.Write(line); err != nil {
		return ev, err
	}
	if err := l.file.Sync(); err != nil {
		return ev, err
	}
	l.seq = ev.Seq
	l.prevHash = ev.Hash
	return ev, nil
}

// Close closes the underlying file.
func (l *EvidenceLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func eventHash(ev EvidenceEvent) (string, error) {
	ev.ID = ""
	ev.Hash = ""
	ev.MAC = ""
	raw, err := json.Marshal(ev)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(ev.PrevHash))
	h.Write([]byte("\n"))
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyResult summarizes a chain verification pass.
type VerifyResult struct {
	Path       string `json:"path"`
	Events     uint64 `json:"events"`
	Valid      bool   `json:"valid"`
	BrokenAt   uint64 `json:"broken_at,omitempty"`
	Reason     string `json:"reason,omitempty"`
	LastHash   string `json:"last_hash,omitempty"`
	MACChecked bool   `json:"mac_checked"`
}

// VerifyEvidenceFile recomputes every link and (when key is non-empty) every
// MAC. It stops at the first broken record.
func VerifyEvidenceFile(path string, key []byte) (VerifyResult, error) {
	res := VerifyResult{Path: path, MACChecked: len(key) > 0}
	f, err := os.Open(path)
	if err != nil {
		return res, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var prev string
	var n uint64
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		n++
		var ev EvidenceEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			res.BrokenAt = n
			res.Reason = "invalid json: " + err.Error()
			return res, nil
		}
		if ev.Seq != n {
			res.BrokenAt = n
			res.Reason = fmt.Sprintf("seq mismatch: want %d got %d", n, ev.Seq)
			return res, nil
		}
		if ev.PrevHash != prev {
			res.BrokenAt = n
			res.Reason = "prev_hash mismatch"
			return res, nil
		}
		got, err := eventHash(ev)
		if err != nil {
			return res, err
		}
		if got != ev.Hash {
			res.BrokenAt = n
			res.Reason = "hash mismatch"
			return res, nil
		}
		if ev.ID != got[:16] {
			res.BrokenAt = n
			res.Reason = "id mismatch"
			return res, nil
		}
		if len(key) > 0 {
			if ev.MAC == "" {
				res.BrokenAt = n
				res.Reason = "missing mac"
				return res, nil
			}
			mac := hmac.New(sha256.New, key)
			mac.Write([]byte(got))
			want := hex.EncodeToString(mac.Sum(nil))
			if !hmac.Equal([]byte(want), []byte(ev.MAC)) {
				res.BrokenAt = n
				res.Reason = "mac mismatch"
				return res, nil
			}
		}
		prev = ev.Hash
	}
	if err := sc.Err(); err != nil {
		return res, err
	}
	res.Events = n
	res.LastHash = prev
	res.Valid = true
	return res, nil
}

// ReadEvidenceTail returns up to limit events from the end of the log.
func ReadEvidenceTail(path string, limit int) ([]EvidenceEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []EvidenceEvent{}, nil
		}
		return nil, err
	}
	lines := strings.Split(string(raw), "\n")
	var events []EvidenceEvent
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev EvidenceEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return nil, fmt.Errorf("evidence line: %w", err)
		}
		events = append(events, ev)
	}
	if len(events) > limit {
		events = events[len(events)-limit:]
	}
	return events, nil
}

func hashText(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
