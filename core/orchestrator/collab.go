package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// AgentDescriptor identifies an agent and its roles/capabilities.
type AgentDescriptor struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Roles        []string `json:"roles,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// AgentMessage is the unit exchanged by collaborating agents.
type AgentMessage struct {
	From    string         `json:"from"`
	To      string         `json:"to"`
	Kind    string         `json:"kind"`
	Payload map[string]any `json:"payload,omitempty"`
	Time    time.Time      `json:"time"`
}

// Agent is the minimal collaboration contract. Agents may wrap an LLM,
// a workflow task, or a deterministic tool adapter.
type Agent interface {
	Descriptor() AgentDescriptor
	Handle(ctx context.Context, message AgentMessage) (AgentMessage, error)
}

// AgentCoordinator routes messages between registered agents and records a
// bounded, in-memory transcript for collaboration/audit surfaces.
type AgentCoordinator struct {
	mu       sync.RWMutex
	agents   map[string]Agent
	history  []AgentMessage
	maxLog   int
	muHandle sync.Mutex // serialises Send history append ordering
}

func NewAgentCoordinator() *AgentCoordinator {
	return &AgentCoordinator{agents: make(map[string]Agent), maxLog: 1000}
}

func (c *AgentCoordinator) Register(agent Agent) error {
	if agent == nil {
		return errors.New("agent is nil")
	}
	desc := agent.Descriptor()
	if strings.TrimSpace(desc.ID) == "" {
		return errors.New("agent id is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.agents[desc.ID]; exists {
		return fmt.Errorf("agent %q already registered", desc.ID)
	}
	c.agents[desc.ID] = agent
	return nil
}

func (c *AgentCoordinator) Descriptors() []AgentDescriptor {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]AgentDescriptor, 0, len(c.agents))
	for _, agent := range c.agents {
		out = append(out, agent.Descriptor())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Send delivers a direct message and returns the recipient's reply.
func (c *AgentCoordinator) Send(ctx context.Context, message AgentMessage) (AgentMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.RLock()
	agent, ok := c.agents[message.To]
	c.mu.RUnlock()
	if !ok {
		return AgentMessage{}, fmt.Errorf("unknown agent %q", message.To)
	}
	if message.Time.IsZero() {
		message.Time = time.Now().UTC()
	}
	reply, err := agent.Handle(ctx, message)
	c.record(message)
	if err != nil {
		return reply, fmt.Errorf("agent %s: %w", message.To, err)
	}
	if reply.From == "" {
		reply.From = message.To
	}
	if reply.To == "" {
		reply.To = message.From
	}
	if reply.Kind == "" {
		reply.Kind = message.Kind
	}
	if reply.Time.IsZero() {
		reply.Time = time.Now().UTC()
	}
	c.record(reply)
	return reply, nil
}

// Broadcast sends the same message to every registered agent except the
// sender, returning replies and any per-agent errors.
func (c *AgentCoordinator) Broadcast(ctx context.Context, message AgentMessage) ([]AgentMessage, []error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.RLock()
	ids := make([]string, 0, len(c.agents))
	for id := range c.agents {
		if id != message.From {
			ids = append(ids, id)
		}
	}
	c.mu.RUnlock()
	sort.Strings(ids)
	replies := make([]AgentMessage, 0, len(ids))
	var errs []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		msg := message
		msg.To = id
		reply, err := c.Send(ctx, msg)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		replies = append(replies, reply)
	}
	return replies, errs
}

func (c *AgentCoordinator) History() []AgentMessage {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]AgentMessage(nil), c.history...)
}

func (c *AgentCoordinator) record(message AgentMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.history = append(c.history, message)
	if c.maxLog > 0 && len(c.history) > c.maxLog {
		c.history = c.history[len(c.history)-c.maxLog:]
	}
}
