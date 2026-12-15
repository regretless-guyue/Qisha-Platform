// Package lateral coordinates lateral-movement backends while sharing
// credentials, tickets and command output through core/session_state.
package lateral

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/core/execution"
	"github.com/Autumn-27/artex/core/session_state"
)

type Descriptor struct {
	Name         string   `json:"name"`
	Capabilities []string `json:"capabilities,omitempty"`
}

type Request struct {
	Backend      string
	SessionID    string
	TaskID       string
	Actor        string
	Tool         string
	Target       string
	Args         []string
	Risk         execution.Risk
	CredentialID string
	TicketID     string
	ApprovalID   string
	ReuseOutput  bool
	Metadata     map[string]string
}

type Result struct {
	Output    string
	ExitCode  int
	TimedOut  bool
	Truncated bool
}

type Backend interface {
	Descriptor() Descriptor
	Execute(ctx context.Context, request Request, credential *sessionstate.Credential, ticket *sessionstate.Ticket) (Result, error)
}

type Coordinator struct {
	mu       sync.RWMutex
	backends map[string]Backend
	state    *sessionstate.Store
}

func NewCoordinator(state *sessionstate.Store) (*Coordinator, error) {
	if state == nil {
		return nil, errors.New("lateral coordinator: session state store is required")
	}
	return &Coordinator{backends: make(map[string]Backend), state: state}, nil
}

func (c *Coordinator) Register(backend Backend) error {
	if backend == nil {
		return errors.New("lateral backend is nil")
	}
	desc := backend.Descriptor()
	name := strings.TrimSpace(desc.Name)
	if name == "" {
		return errors.New("lateral backend name is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.backends[name]; exists {
		return fmt.Errorf("lateral backend %q already registered", name)
	}
	c.backends[name] = backend
	return nil
}

func (c *Coordinator) Descriptors() []Descriptor {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Descriptor, 0, len(c.backends))
	for _, backend := range c.backends {
		out = append(out, backend.Descriptor())
	}
	return out
}

// Reuse resolves shared session state, optionally returns a cached identical
// command result, otherwise invokes the selected backend and records the
// resulting command for later reuse by other modules/agents.
func (c *Coordinator) Reuse(ctx context.Context, req Request) (sessionstate.CommandRecord, error) {
	if c == nil || c.state == nil {
		return sessionstate.CommandRecord{}, errors.New("lateral coordinator is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(req.Backend) == "" || strings.TrimSpace(req.Tool) == "" || strings.TrimSpace(req.Target) == "" {
		return sessionstate.CommandRecord{}, errors.New("lateral request requires backend, tool and target")
	}
	if !req.Risk.Valid() {
		req.Risk = execution.RiskMedium
	}
	c.mu.RLock()
	backend, ok := c.backends[req.Backend]
	c.mu.RUnlock()
	if !ok {
		return sessionstate.CommandRecord{}, fmt.Errorf("unknown lateral backend %q", req.Backend)
	}
	var credential *sessionstate.Credential
	if req.CredentialID != "" {
		cred, found := c.state.GetCredential(req.CredentialID)
		if !found {
			return sessionstate.CommandRecord{}, fmt.Errorf("credential %q not found", req.CredentialID)
		}
		if cred.Expired(time.Now()) {
			return sessionstate.CommandRecord{}, fmt.Errorf("credential %q has expired", req.CredentialID)
		}
		if cred.Target != "" && cred.Target != req.Target {
			return sessionstate.CommandRecord{}, fmt.Errorf("credential %q is bound to a different target", req.CredentialID)
		}
		copyCred := cred
		credential = &copyCred
	}
	var ticket *sessionstate.Ticket
	if req.TicketID != "" {
		tick, found := c.state.GetTicket(req.TicketID)
		if !found {
			return sessionstate.CommandRecord{}, fmt.Errorf("ticket %q not found", req.TicketID)
		}
		if tick.Expired(time.Now()) {
			return sessionstate.CommandRecord{}, fmt.Errorf("ticket %q has expired", req.TicketID)
		}
		if tick.Target != "" && tick.Target != req.Target {
			return sessionstate.CommandRecord{}, fmt.Errorf("ticket %q is bound to a different target", req.TicketID)
		}
		copyTicket := tick
		ticket = &copyTicket
	}
	if req.ReuseOutput {
		if cached, ok := c.state.FindReusableCommand(req.SessionID, req.Tool, req.Target, req.Args); ok {
			return cached, nil
		}
	}
	result, err := backend.Execute(ctx, req, credential, ticket)
	if err != nil {
		return sessionstate.CommandRecord{}, fmt.Errorf("lateral backend %s: %w", req.Backend, err)
	}
	record, err := c.state.PutCommand(sessionstate.CommandRecord{
		SessionID: req.SessionID,
		TaskID:    req.TaskID,
		Tool:      req.Tool,
		Target:    req.Target,
		Args:      append([]string(nil), req.Args...),
		Backend:   req.Backend,
		Risk:      string(req.Risk),
		Output:    result.Output,
		ExitCode:  result.ExitCode,
		TimedOut:  result.TimedOut,
		Truncated: result.Truncated,
		Metadata:  req.Metadata,
	})
	if err != nil {
		return sessionstate.CommandRecord{}, err
	}
	return record, nil
}
