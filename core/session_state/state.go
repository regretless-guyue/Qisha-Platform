// Package sessionstate is the shared, concurrency-safe session store used by
// lateral movement, C2 and agent collaboration modules. It centralises
// credential, ticket and command-output reuse instead of keeping per-module
// copies of the same context.
package sessionstate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

type Credential struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	Principal string            `json:"principal"`
	Secret    string            `json:"secret,omitempty"`
	Target    string            `json:"target,omitempty"`
	Source    string            `json:"source,omitempty"`
	ExpiresAt *time.Time        `json:"expires_at,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

func (c Credential) Expired(now time.Time) bool {
	return c.ExpiresAt != nil && !now.Before(*c.ExpiresAt)
}

type Ticket struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	Principal string            `json:"principal"`
	Value     string            `json:"value,omitempty"`
	Target    string            `json:"target,omitempty"`
	Source    string            `json:"source,omitempty"`
	ExpiresAt *time.Time        `json:"expires_at,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

func (t Ticket) Expired(now time.Time) bool {
	return t.ExpiresAt != nil && !now.Before(*t.ExpiresAt)
}

type CommandRecord struct {
	ID         string            `json:"id"`
	SessionID  string            `json:"session_id,omitempty"`
	TaskID     string            `json:"task_id,omitempty"`
	Tool       string            `json:"tool"`
	Target     string            `json:"target,omitempty"`
	Args       []string          `json:"args,omitempty"`
	ArgsHash   string            `json:"args_hash"`
	Backend    string            `json:"backend,omitempty"`
	Risk       string            `json:"risk,omitempty"`
	Output     string            `json:"output,omitempty"`
	OutputHash string            `json:"output_hash,omitempty"`
	ExitCode   int               `json:"exit_code"`
	TimedOut   bool              `json:"timed_out,omitempty"`
	Truncated  bool              `json:"truncated,omitempty"`
	Timestamp  time.Time         `json:"timestamp"`
	Metadata   map[string]string `json:"metadata,omitempty"`
}

// Snapshot is a redacted-by-default serialisable view for APIs.
type Snapshot struct {
	Credentials []Credential    `json:"credentials"`
	Tickets     []Ticket        `json:"tickets"`
	Commands    []CommandRecord `json:"commands"`
}

type Store struct {
	mu           sync.RWMutex
	credentials  map[string]Credential
	tickets      map[string]Ticket
	commands     []CommandRecord
	seq          uint64
	maxCommands  int
	now          func() time.Time
	redactedMark string
}

func NewStore() *Store {
	return &Store{
		credentials:  make(map[string]Credential),
		tickets:      make(map[string]Ticket),
		maxCommands:  1000,
		now:          time.Now,
		redactedMark: "[redacted]",
	}
}

func (s *Store) PutCredential(c Credential) (Credential, error) {
	if s == nil {
		return Credential{}, errors.New("session state store is nil")
	}
	if c.Kind == "" || c.Principal == "" {
		return Credential{}, errors.New("credential requires kind and principal")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.ID == "" {
		s.seq++
		c.ID = fmt.Sprintf("cred-%d", s.seq)
	}
	c.Metadata = copyStringMap(c.Metadata)
	if c.ExpiresAt != nil {
		t := *c.ExpiresAt
		c.ExpiresAt = &t
	}
	s.credentials[c.ID] = c
	return c, nil
}

func (s *Store) GetCredential(id string) (Credential, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.credentials[id]
	if !ok {
		return Credential{}, false
	}
	c.Metadata = copyStringMap(c.Metadata)
	if c.ExpiresAt != nil {
		t := *c.ExpiresAt
		c.ExpiresAt = &t
	}
	return c, true
}

func (s *Store) PutTicket(t Ticket) (Ticket, error) {
	if s == nil {
		return Ticket{}, errors.New("session state store is nil")
	}
	if t.Kind == "" || t.Principal == "" || t.Value == "" {
		return Ticket{}, errors.New("ticket requires kind, principal and value")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.ID == "" {
		s.seq++
		t.ID = fmt.Sprintf("ticket-%d", s.seq)
	}
	t.Metadata = copyStringMap(t.Metadata)
	if t.ExpiresAt != nil {
		value := *t.ExpiresAt
		t.ExpiresAt = &value
	}
	s.tickets[t.ID] = t
	return t, nil
}

func (s *Store) GetTicket(id string) (Ticket, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tickets[id]
	if !ok {
		return Ticket{}, false
	}
	t.Metadata = copyStringMap(t.Metadata)
	if t.ExpiresAt != nil {
		value := *t.ExpiresAt
		t.ExpiresAt = &value
	}
	return t, true
}

// PutCommand records a command result and computes stable argument/output
// hashes. Callers should record secrets only in metadata if required; command
// output is kept for explicit reuse and is redacted by Snapshot by default.
func (s *Store) PutCommand(record CommandRecord) (CommandRecord, error) {
	if s == nil {
		return CommandRecord{}, errors.New("session state store is nil")
	}
	if record.Tool == "" {
		return CommandRecord{}, errors.New("command record requires tool")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if record.Timestamp.IsZero() {
		record.Timestamp = s.now().UTC()
	}
	if record.ID == "" {
		s.seq++
		record.ID = fmt.Sprintf("cmd-%d", s.seq)
	}
	record.Args = append([]string(nil), record.Args...)
	record.ArgsHash = argsHash(record.Args)
	if record.OutputHash == "" {
		record.OutputHash = hashText(record.Output)
	}
	record.Metadata = copyStringMap(record.Metadata)
	s.commands = append(s.commands, record)
	if s.maxCommands > 0 && len(s.commands) > s.maxCommands {
		s.commands = append([]CommandRecord(nil), s.commands[len(s.commands)-s.maxCommands:]...)
	}
	return record, nil
}

// FindReusableCommand finds the newest command with identical session, tool,
// target and argument hash. It enables other agents/modules to reuse prior
// command output without re-running a redundant operation.
func (s *Store) FindReusableCommand(sessionID, tool, target string, args []string) (CommandRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	wantArgs := argsHash(args)
	for i := len(s.commands) - 1; i >= 0; i-- {
		record := s.commands[i]
		if record.SessionID != sessionID || record.Tool != tool || record.Target != target {
			continue
		}
		if record.ArgsHash != wantArgs {
			continue
		}
		record.Args = append([]string(nil), record.Args...)
		record.Metadata = copyStringMap(record.Metadata)
		return record, true
	}
	return CommandRecord{}, false
}

// Snapshot returns a deterministic, copy-safe view. Unless reveal is true,
// credential/ticket secrets and raw command outputs are replaced by a marker.
func (s *Store) Snapshot(reveal bool) Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := Snapshot{
		Credentials: make([]Credential, 0, len(s.credentials)),
		Tickets:     make([]Ticket, 0, len(s.tickets)),
		Commands:    make([]CommandRecord, 0, len(s.commands)),
	}
	for _, c := range s.credentials {
		c = cloneCredential(c)
		if !reveal {
			c.Secret = s.redactedMark
		}
		out.Credentials = append(out.Credentials, c)
	}
	for _, t := range s.tickets {
		t = cloneTicket(t)
		if !reveal {
			t.Value = s.redactedMark
		}
		out.Tickets = append(out.Tickets, t)
	}
	for _, record := range s.commands {
		record.Args = append([]string(nil), record.Args...)
		record.Metadata = copyStringMap(record.Metadata)
		if !reveal {
			record.Output = ""
		}
		out.Commands = append(out.Commands, record)
	}
	return out
}

func cloneCredential(c Credential) Credential {
	c.Metadata = copyStringMap(c.Metadata)
	if c.ExpiresAt != nil {
		t := *c.ExpiresAt
		c.ExpiresAt = &t
	}
	return c
}

func cloneTicket(t Ticket) Ticket {
	t.Metadata = copyStringMap(t.Metadata)
	if t.ExpiresAt != nil {
		value := *t.ExpiresAt
		t.ExpiresAt = &value
	}
	return t
}

func copyStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func argsHash(args []string) string {
	h := sha256.New()
	for _, arg := range args {
		fmt.Fprintf(h, "%d:%s\x00", len(arg), arg)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func hashText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
